package steamcommunity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetMarketPriceOverview(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/market/priceoverview/" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if got := r.URL.Query().Get("appid"); got != "440" {
			t.Errorf("appid=%q, want 440", got)
		}
		if got := r.URL.Query().Get("currency"); got != "1" {
			t.Errorf("currency=%q, want 1", got)
		}
		if got := r.URL.Query().Get("market_hash_name"); got != "Earbuds" {
			t.Errorf("market_hash_name=%q, want Earbuds", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"lowest_price":"$1.50","median_price":"$1.75","volume":"42"}`))
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	o, err := c.GetMarketPriceOverview(context.Background(), 440, 1, "Earbuds")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !o.Success || o.MedianPrice != "$1.75" || o.LowestPrice != "$1.50" || o.Volume != "42" {
		t.Errorf("unexpected overview: %+v", o)
	}
}

func TestSellMarketItemSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/market/sellitem/" || r.Method != http.MethodPost {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		_ = r.ParseForm()
		if got := r.PostFormValue("sessionid"); got != "test-session-id" {
			t.Errorf("sessionid=%q, want test-session-id", got)
		}
		if got := r.PostFormValue("appid"); got != "440" {
			t.Errorf("appid=%q, want 440", got)
		}
		if got := r.PostFormValue("price"); got != "87" {
			t.Errorf("price=%q, want 87", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"requires_confirmation":1,"needs_mobile_confirmation":true}`))
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	res, err := c.SellMarketItem(context.Background(), 440, 2, 1234, 1, 87)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Success || !res.MobileConfirmationRequired {
		t.Errorf("unexpected result: %+v", res)
	}
}

func TestSellMarketItemTypedErrors(t *testing.T) {
	cases := []struct {
		name    string
		message string
		want    error
	}{
		{"item server down", "The game's item server may be down", ErrMarketItemServerDown},
		{"pending", "You already have a listing for this item pending confirmation", ErrMarketPendingConfirmation},
		{"not in inventory", "The item specified is no longer in your inventory", ErrMarketItemNotInInventory},
		{"wallet full", "You must spend some Steam Wallet funds or remove some", ErrMarketWalletTooMuchMoney},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := tc.message
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"success":false,"message":` + jsonQuote(msg) + `}`))
			}))
			defer srv.Close()

			c := newTestCommunity(t, srv.URL)
			c.httpClient.Transport = rewriteHostTransport(srv)

			_, err := c.SellMarketItem(context.Background(), 440, 2, 1, 1, 50)
			if !errors.Is(err, tc.want) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// TestGetMyMarketListingIDs: IDs come from the /mylistings/render/ JSON
// endpoint, NOT the /market/ home page — the whole point of the switch is
// to stop a delist walk from hammering the rate-limited home page. The
// handler 404s anything else, so a regression back to /market/ fails here.
func TestGetMyMarketListingIDs(t *testing.T) {
	var gotPath, gotCount string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if r.URL.Path != "/market/mylistings/render/" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		gotCount = r.URL.Query().Get("count")
		resultsHTML := jsonQuote(strings.Join([]string{
			sampleListingRow("1000000000001", "item A", "$0.08 USD", "$0.06 USD", "18 Apr", "999001"),
			sampleListingRow("1000000000002", "item B", "$0.09 USD", "$0.07 USD", "18 Apr", "999002"),
		}, ""))
		body := `{"success":true,"pagesize":2,"total_count":2,"results_html":` + resultsHTML + `}`
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	ids, err := c.GetMyMarketListingIDs(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotPath != "/market/mylistings/render/" {
		t.Errorf("fetched %q, want the render endpoint", gotPath)
	}
	if gotCount != "100" {
		t.Errorf("count = %q, want 100 (home page only yielded ~10)", gotCount)
	}
	if len(ids) != 2 || ids[0] != "1000000000001" || ids[1] != "1000000000002" {
		t.Errorf("unexpected ids: %v", ids)
	}
}

// TestGetWalletBalance: the balance comes from the store's add-funds JSON,
// on store.steampowered.com — a different rate-limit bucket from the market.
func TestGetWalletBalance(t *testing.T) {
	var gotHost, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost, gotPath = r.Host, r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":1,"currency":"RUB","country_code":"RU",` +
			`"amounts":[15000,30000],"user_wallet":{"amount":"5051","currency":"RUB"}}`))
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	bal, err := c.GetWalletBalance(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotHost != "store.steampowered.com" {
		t.Errorf("host = %q, want store.steampowered.com", gotHost)
	}
	if gotPath != "/api/getfundwalletinfo" {
		t.Errorf("path = %q, want /api/getfundwalletinfo", gotPath)
	}
	if bal.Balance != 5051 {
		t.Errorf("Balance = %d, want 5051", bal.Balance)
	}
	if bal.CurrencyCode != "RUB" || bal.Currency != 5 {
		t.Errorf("currency = %q/%d, want RUB/5", bal.CurrencyCode, bal.Currency)
	}
	if bal.CountryCode != "RU" {
		t.Errorf("CountryCode = %q, want RU", bal.CountryCode)
	}
}

func TestParseWalletBalance(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantErr  error
		wantBal  int
		wantCurr int
	}{
		{
			name:     "wallet currency wins over storefront currency",
			body:     `{"success":1,"currency":"USD","user_wallet":{"amount":"120","currency":"KZT"}}`,
			wantBal:  120,
			wantCurr: 37,
		},
		{
			// A code outside walletCurrencyIDs must resolve to 0 —
			// "unverified" — never a guessed id, which would mislabel
			// real money in the dashboard.
			name:     "unknown ISO code yields currency 0, not a guess",
			body:     `{"success":1,"user_wallet":{"amount":"7","currency":"XYZ"}}`,
			wantBal:  7,
			wantCurr: 0,
		},
		{
			name:    "logged out: no user_wallet",
			body:    `{"success":1,"currency":"USD","amounts":[500]}`,
			wantErr: ErrWalletBalanceUnavailable,
		},
		{
			name:    "success=0",
			body:    `{"success":0,"user_wallet":{"amount":"5","currency":"USD"}}`,
			wantErr: ErrWalletBalanceUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseWalletBalance([]byte(tc.body))
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Balance != tc.wantBal {
				t.Errorf("Balance = %d, want %d", got.Balance, tc.wantBal)
			}
			if got.Currency != tc.wantCurr {
				t.Errorf("Currency = %d, want %d", got.Currency, tc.wantCurr)
			}
		})
	}
}

func TestGetMyPendingMarketListings(t *testing.T) {
	// Fixture shape mirrors Steam's /market/ page: one pending row
	// (cancel-button href calls CancelMarketListingConfirmation) plus
	// two active rows (RemoveMarketListing). The pending scraper must
	// pick only the pending row despite identical row classes.
	const body = `<html>
<div id="tabContentsMyListings">
  <div class="market_listing_row market_recent_listing_row listing_1000000000001" id="mylisting_1000000000001">
    <div class="market_listing_cancel_button">
      <a href="javascript:CancelMarketListingConfirmation('mylisting', '1000000000001', 440, '2', '2000000001')">Cancel</a>
    </div>
  </div>
</div>
<div id="tabContentsMyActiveMarketListingsTable">
  <div class="market_listing_row market_recent_listing_row listing_1000000000002" id="mylisting_1000000000002">
    <div class="market_listing_cancel_button">
      <a href="javascript:RemoveMarketListing('mylisting', '1000000000002', 440, '2', '2000000002')">Remove</a>
    </div>
  </div>
  <div class="market_listing_row market_recent_listing_row listing_1000000000003" id="mylisting_1000000000003">
    <div class="market_listing_cancel_button">
      <a href="javascript:RemoveMarketListing('mylisting', '1000000000003', 440, '2', '2000000003')">Remove</a>
    </div>
  </div>
</div>
</html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	got, err := c.GetMyPendingMarketListings(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d pending listings, want 1: %+v", len(got), got)
	}
	want := PendingListing{ListingID: "1000000000001", AssetID: "2000000001"}
	if got[0] != want {
		t.Errorf("got %+v, want %+v", got[0], want)
	}
}

func TestGetMyPendingMarketListingsDeduplicates(t *testing.T) {
	// Same pending listing rendered twice (Steam's HTML can duplicate
	// rows on slow re-renders). Scraper must dedupe by listing_id.
	const body = `<html>
<a href="javascript:CancelMarketListingConfirmation('mylisting', '111', 440, '2', '222')">Cancel</a>
<a href="javascript:CancelMarketListingConfirmation('mylisting', '111', 440, '2', '222')">Cancel dup</a>
<a href="javascript:CancelMarketListingConfirmation('mylisting', '333', 440, '2', '444')">Cancel</a>
</html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	got, err := c.GetMyPendingMarketListings(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d, want 2 after dedup: %+v", len(got), got)
	}
	if got[0].ListingID != "111" || got[1].ListingID != "333" {
		t.Errorf("unexpected order/ids: %+v", got)
	}
}

func TestCancelMarketListing(t *testing.T) {
	var gotPath, gotSession string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = r.ParseForm()
		gotSession = r.PostFormValue("sessionid")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	if err := c.CancelMarketListing(context.Background(), "1000000000001"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasSuffix(gotPath, "/market/removelisting/1000000000001") {
		t.Errorf("path=%q, want suffix /market/removelisting/1000000000001", gotPath)
	}
	if gotSession != "test-session-id" {
		t.Errorf("sessionid=%q, want test-session-id", gotSession)
	}
}

// jsonQuote produces a JSON-quoted string literal — enough for simple
// test fixtures that don't need full JSON marshaling. Escapes CR/LF
// in addition to backslash and quote so multiline HTML fixtures are
// embeddable as JSON string values.
func jsonQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`)
	return `"` + r.Replace(s) + `"`
}

// sampleListingRow builds one row of results_html matching Steam's
// real markup — nested price spans with title-attribute markers,
// a market_listing_listed_date_combined wrapper for the "Listed: …"
// line, the anchor-based item name link, and the RemoveMarketListing
// cancel-button call that carries (app, context, asset) IDs.
func sampleListingRow(id, name, buyerPrice, sellerPrice, listedDate, assetID string) string {
	return `<div class="market_listing_row market_recent_listing_row listing_` + id + `" id="mylisting_` + id + `">
    <img class="market_listing_item_img" alt="" />
    <div class="market_listing_right_cell market_listing_my_price">
        <span class="market_table_value">
            <span class="market_listing_price">
                <span style="display: inline-block">
                    <span title="This is the price the buyer pays.">
                        ` + buyerPrice + `
                    </span>
                    <br>
                    <span title="This is how much you will receive." style="color: #AFAFAF">
                        (` + sellerPrice + `)
                    </span>
                </span>
            </span>
        </span>
    </div>
    <div class="market_listing_right_cell market_listing_listed_date can_combine">
        ` + listedDate + `
    </div>
    <div class="market_listing_item_name_block">
        <span id="mylisting_` + id + `_name" class="market_listing_item_name">
            <a class="market_listing_item_name_link" href="https://steamcommunity.com/market/listings/440/` + name + `">` + name + `</a>
        </span>
        <br/>
        <span class="market_listing_game_name">Team Fortress 2</span>
        <div class="market_listing_listed_date_combined">
            Listed: ` + listedDate + `
        </div>
    </div>
    <div class="market_listing_cancel_button">
        <a href="javascript:RemoveMarketListing('mylisting', '` + id + `', 440, '2', '` + assetID + `')">Remove</a>
    </div>
</div>`
}

func TestParseMarketListingsHappyPath(t *testing.T) {
	html := strings.Join([]string{
		sampleListingRow("4000000000001", "Secret Saxton", "$0.08 USD", "$0.06 USD", "18 Apr", "999001"),
		sampleListingRow("4000000000002", "Mann Co. Supply Crate Key", "$2.50 USD", "$2.10 USD", "17 Apr", "999002"),
	}, "\n")

	got := parseMarketListings(html)
	if len(got) != 2 {
		t.Fatalf("got %d rows, want 2", len(got))
	}

	if got[0].ID != "4000000000001" {
		t.Errorf("row0.ID = %q", got[0].ID)
	}
	if got[0].Asset == nil || got[0].Asset.MarketHashName != "Secret Saxton" {
		t.Errorf("row0.Asset.MarketHashName = %+v", got[0].Asset)
	}
	if got[0].PriceText != "$0.08 USD" {
		t.Errorf("row0.PriceText = %q", got[0].PriceText)
	}
	// The _combined wrapper includes the "Listed:" prefix.
	if got[0].CreatedText != "Listed: 18 Apr" {
		t.Errorf("row0.CreatedText = %q", got[0].CreatedText)
	}

	if got[1].ID != "4000000000002" || got[1].Asset == nil || got[1].Asset.MarketHashName != "Mann Co. Supply Crate Key" {
		t.Errorf("row1 = %+v asset=%+v", got[1], got[1].Asset)
	}
	if got[1].PriceText != "$2.50 USD" {
		t.Errorf("row1.PriceText = %q", got[1].PriceText)
	}
}

func TestFirstInnerText(t *testing.T) {
	cases := []struct {
		name   string
		html   string
		marker string
		want   string
	}{
		{
			name:   "direct child text",
			html:   `<a class="x">Hello</a>`,
			marker: `class="x"`,
			want:   "Hello",
		},
		{
			name:   "nested spans — innermost text wins",
			html:   `<span class="x"><span><span>Deep</span></span></span>`,
			marker: `class="x"`,
			want:   "Deep",
		},
		{
			name:   "leading whitespace and nested tags skipped",
			html:   "<span class=\"x\">\n\t<span>\n\t\tListed\n\t</span>\n</span>",
			marker: `class="x"`,
			want:   "Listed",
		},
		{
			name:   "multi-line text preserved as single line",
			html:   "<span class=\"x\">Listed:\n18 Apr</span>",
			marker: `class="x"`,
			want:   "Listed: 18 Apr",
		},
		{
			name:   "marker not found",
			html:   `<a class="y">Hello</a>`,
			marker: `class="x"`,
			want:   "",
		},
		{
			name:   "empty element",
			html:   `<span class="x"></span>`,
			marker: `class="x"`,
			want:   "",
		},
		{
			name:   "self-closing tag before text doesn't stop accumulation",
			html:   `<span class="x"><br/>Hello</span>`,
			marker: `class="x"`,
			want:   "Hello",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := firstInnerText(tc.html, tc.marker); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseMarketListingsLocaleIndependent(t *testing.T) {
	// A listing row as Steam would render it for a German-locale
	// account: title attributes in German, "Eingestellt:" prefix
	// on the date, price formatted with comma. Class names and
	// element structure are invariant, so the parser still works.
	row := `<div id="mylisting_8000000000001" class="market_listing_row">
    <div class="market_listing_right_cell market_listing_my_price">
        <span class="market_listing_price">
            <span style="display: inline-block">
                <span title="Dies ist der Preis, den der Käufer bezahlt.">
                    0,08 €
                </span>
                <br>
                <span title="So viel erhältst du." style="color: #AFAFAF">
                    (0,06 €)
                </span>
            </span>
        </span>
    </div>
    <div class="market_listing_item_name_block">
        <a class="market_listing_item_name_link" href="#">Secret Saxton</a>
        <div class="market_listing_listed_date_combined">
            Eingestellt: 18. Apr.
        </div>
    </div>
</div>`
	got := parseMarketListings(row)
	if len(got) != 1 {
		t.Fatalf("len = %d", len(got))
	}
	if got[0].PriceText != "0,08 €" {
		t.Errorf("German PriceText = %q, want 0,08 €", got[0].PriceText)
	}
	if got[0].CreatedText != "Eingestellt: 18. Apr." {
		t.Errorf("German CreatedText = %q", got[0].CreatedText)
	}
}

func TestParseWalletFeeInfo(t *testing.T) {
	// g_rgWalletInfo as Steam embeds it for a logged-in KZT account: numeric
	// fee fields are quoted strings, wallet_currency is bare.
	page := `<html><head><script>
		var g_rgWalletInfo = {"wallet_currency":37,"wallet_country":"KZ","wallet_fee":"1","wallet_fee_minimum":"500","wallet_fee_percent":"0.05","wallet_publisher_fee_percent_default":"0.10","wallet_currency_increment":"100","wallet_fee_base":"0","wallet_balance":"12345","wallet_max_balance":"5000000"};
	</script></head><body>market</body></html>`

	info, err := parseWalletFeeInfo([]byte(page))
	if err != nil {
		t.Fatalf("parseWalletFeeInfo: %v", err)
	}
	if info.Currency != 37 || info.FeeMinimum != 500 || info.FeeBase != 0 ||
		info.FeePercent != 0.05 || info.PublisherFeePercentDefault != 0.10 ||
		info.CurrencyIncrement != 100 {
		t.Errorf("parsed %+v, want currency=37 min=500 base=0 pct=0.05 pub=0.10 incr=100", *info)
	}
	if info.Balance != 12345 || info.MaxBalance != 5000000 {
		t.Errorf("parsed balance=%d max=%d, want 12345/5000000", info.Balance, info.MaxBalance)
	}

	// Page without the wallet balance/cap fields still parses (they're
	// best-effort); the required fee minimum is present so it's not an error.
	noBal := `<html><head><script>
		var g_rgWalletInfo = {"wallet_currency":1,"wallet_fee_minimum":"1","wallet_fee_base":"0","wallet_fee_percent":"0.05","wallet_publisher_fee_percent_default":"0.10","wallet_currency_increment":"1"};
	</script></head><body>market</body></html>`
	if info, err := parseWalletFeeInfo([]byte(noBal)); err != nil {
		t.Errorf("no-balance page: unexpected err %v", err)
	} else if info.Balance != 0 || info.MaxBalance != 0 {
		t.Errorf("no-balance page: balance=%d max=%d, want 0/0", info.Balance, info.MaxBalance)
	}

	// No g_rgWalletInfo (stripped page) -> ErrWalletFeeInfoUnavailable.
	if _, err := parseWalletFeeInfo([]byte(`<html><body>install steam</body></html>`)); !errors.Is(err, ErrWalletFeeInfoUnavailable) {
		t.Errorf("stripped page err = %v, want ErrWalletFeeInfoUnavailable", err)
	}
}

func TestParseExtractsAssetRefFromCancelButton(t *testing.T) {
	// The RemoveMarketListing call lives AFTER the inner
	// mylisting_<id>_name span. A naive prefix scan would clip
	// the row chunk before the cancel button; the parser's
	// rowSplitRE (digits + literal `"`) avoids that.
	html := sampleListingRow("4000000000001", "Secret Saxton", "$0.08 USD", "$0.06 USD", "18 Apr", "999001")
	got := parseMarketListings(html)
	if len(got) != 1 {
		t.Fatalf("len = %d", len(got))
	}
	a := got[0].Asset
	if a == nil {
		t.Fatal("Asset is nil")
	}
	if a.AppID != 440 || a.ContextID != "2" || a.AssetID != "999001" {
		t.Errorf("asset ref = %+v", a)
	}
}

func TestParseMarketListingsDateFallback(t *testing.T) {
	// Older responses sometimes omit the _combined wrapper — the
	// parser should fall back to the short date field. No cancel
	// button here, so Asset legitimately stays nil.
	html := `<div class="market_listing_row" id="mylisting_5000000000001">
    <div class="market_listing_right_cell market_listing_listed_date can_combine">
        19 Apr
    </div>
    <a class="market_listing_item_name_link">Thing</a>
</div>`
	got := parseMarketListings(html)
	if len(got) != 1 || got[0].CreatedText != "19 Apr" {
		t.Errorf("fallback date = %+v", got)
	}
	if got[0].Asset != nil {
		t.Errorf("Asset should be nil without cancel button, got %+v", got[0].Asset)
	}
}

func TestParseMarketListingsEmpty(t *testing.T) {
	if got := parseMarketListings(""); got != nil {
		t.Errorf("empty html returned %v, want nil", got)
	}
	if got := parseMarketListings("<html><body>nothing here</body></html>"); got != nil {
		t.Errorf("no-rows html returned %v, want nil", got)
	}
}

func TestParseMarketListingsDegradesOnMissingFields(t *testing.T) {
	// A row with the outer id but no item-name link or price span.
	// Parser should still return the row with just the ID filled in
	// — a partial match beats dropping the whole entry.
	html := `<div id="mylisting_9000000000001" class="market_listing_row"></div>`
	got := parseMarketListings(html)
	if len(got) != 1 {
		t.Fatalf("got %d rows, want 1", len(got))
	}
	if got[0].ID != "9000000000001" {
		t.Errorf("ID = %q", got[0].ID)
	}
	if got[0].PriceText != "" || got[0].CreatedText != "" || got[0].Asset != nil {
		t.Errorf("partial row should leave missing fields empty: %+v", got[0])
	}
}

func TestGetMarketListingsRoundTrip(t *testing.T) {
	var gotStart, gotCount string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/market/mylistings/render/" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		gotStart = r.URL.Query().Get("start")
		gotCount = r.URL.Query().Get("count")

		resultsHTML := jsonQuote(strings.Join([]string{
			sampleListingRow("4000000000001", "Secret Saxton", "$0.08 USD", "$0.06 USD", "18 Apr", "999001"),
			sampleListingRow("4000000000002", "Mann Co. Supply Crate Key", "$2.50 USD", "$2.10 USD", "17 Apr", "999002"),
		}, ""))
		// Steam's real response shape: `assets` keyed by
		// app_id → context_id → asset_id. No `listinginfo` —
		// that was removed by Steam at some point.
		assets := `"assets":{
			"440":{"2":{
				"999001":{"appid":440,"contextid":"2","id":"999001","classid":"c1","instanceid":"i1","amount":"1","market_hash_name":"Secret Saxton","name":"Secret Saxton","icon_url":"icon1"},
				"999002":{"appid":440,"contextid":"2","id":"999002","classid":"c2","instanceid":"i2","amount":"1","market_hash_name":"Mann Co. Supply Crate Key","name":"Mann Co. Supply Crate Key","icon_url":"icon2"}
			}}
		}`
		body := `{"success":true,"pagesize":2,"total_count":47,"results_html":` + resultsHTML + `,` + assets + `}`
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	page, err := c.GetMarketListings(context.Background(), 5, 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotStart != "5" || gotCount != "2" {
		t.Errorf("query params start=%q count=%q, want 5/2", gotStart, gotCount)
	}
	if page.Total != 47 {
		t.Errorf("Total = %d, want 47", page.Total)
	}
	if len(page.Listings) != 2 {
		t.Fatalf("len(Listings) = %d, want 2", len(page.Listings))
	}

	// Row 0 should be enriched with asset metadata joined via
	// the HTML-embedded RemoveMarketListing asset_id.
	row0a := page.Listings[0].Asset
	if row0a == nil {
		t.Fatal("row0.Asset is nil")
	}
	if row0a.AssetID != "999001" || row0a.AppID != 440 || row0a.ContextID != "2" {
		t.Errorf("row0 asset ref = %+v", row0a)
	}
	if row0a.ClassID != "c1" || row0a.InstanceID != "i1" || row0a.IconURL != "icon1" {
		t.Errorf("row0 asset meta = %+v", row0a)
	}
	// Asset's market_hash_name wins over HTML-parsed name.
	if row0a.MarketHashName != "Secret Saxton" {
		t.Errorf("row0.Asset.MarketHashName = %q", row0a.MarketHashName)
	}

	// Row 1 should follow the same pattern.
	row1a := page.Listings[1].Asset
	if row1a == nil || row1a.AssetID != "999002" || row1a.IconURL != "icon2" {
		t.Errorf("row1.Asset = %+v", row1a)
	}
}

func TestGetMarketListingsAssetsMissingLeavesFieldsEmpty(t *testing.T) {
	// When assets sidecar is absent or doesn't contain the
	// referenced ID, the asset fields stay empty but the listing
	// still renders from HTML-parsed data.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resultsHTML := jsonQuote(sampleListingRow("4000000000003", "Thing", "$1.00 USD", "$0.85 USD", "17 Apr", "999003"))
		body := `{"success":true,"pagesize":1,"total_count":1,"results_html":` + resultsHTML + `}`
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	page, err := c.GetMarketListings(context.Background(), 0, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(page.Listings) != 1 {
		t.Fatalf("len(Listings) = %d", len(page.Listings))
	}
	a := page.Listings[0].Asset
	if a == nil {
		t.Fatal("Asset should be populated from cancel-button even without assets map")
	}
	// asset_id is still extracted from the HTML cancel call,
	// even when the assets map lookup fails.
	if a.AssetID != "999003" || a.AppID != 440 || a.ContextID != "2" {
		t.Errorf("asset ref = %+v", a)
	}
	// But the per-asset metadata (class, icon, …) stays empty.
	if a.ClassID != "" || a.IconURL != "" || a.InstanceID != "" {
		t.Errorf("expected asset lookup to miss: %+v", a)
	}
}

func TestGetMarketListingsClampsCount(t *testing.T) {
	var gotCount string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCount = r.URL.Query().Get("count")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"pagesize":100,"total_count":0,"results_html":""}`))
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	// Requesting 500 gets capped to 100 (Steam's hard ceiling).
	if _, err := c.GetMarketListings(context.Background(), 0, 500); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotCount != "100" {
		t.Errorf("count=%q, want clamped to 100", gotCount)
	}

	// Requesting 0 defaults to 100.
	if _, err := c.GetMarketListings(context.Background(), 0, 0); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotCount != "100" {
		t.Errorf("count=%q with input 0, want default 100", gotCount)
	}
}

func TestGetMarketListingsSurfacesSteamFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":false}`))
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	_, err := c.GetMarketListings(context.Background(), 0, 10)
	if err == nil {
		t.Fatal("expected error when render endpoint returns success=false")
	}
}

func TestCurrencyIncrement(t *testing.T) {
	// The step is a property of the currency, not the sampled order book:
	// cent-granular currencies are 1, whole-major-unit currencies (KZT)
	// are 100, and unknown currencies default to the safe 1.
	if got := currencyIncrement(1); got != 1 {
		t.Errorf("USD (1) increment = %d; want 1", got)
	}
	if got := currencyIncrement(currencyKZT); got != 100 {
		t.Errorf("KZT (%d) increment = %d; want 100", currencyKZT, got)
	}
	if got := currencyIncrement(999); got != 1 {
		t.Errorf("unknown-currency increment = %d; want 1", got)
	}
}

func TestGetMarketItemPageData(t *testing.T) {
	var sawOrderbook, sawPriceHistory bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/market/orderbook":
			sawOrderbook = true
			if got := r.Header.Get("x-valve-request-type"); got != "queryAction" {
				t.Errorf("x-valve-request-type=%q, want queryAction", got)
			}
			if got := r.URL.Query().Get("q"); got != "Load" {
				t.Errorf("q=%q, want Load", got)
			}
			if got := r.URL.Query().Get("qp"); got != `[440,"Test Item"]` {
				t.Errorf("qp=%q, want [440,\"Test Item\"]", got)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"data":{` +
				`"amtMaxBuyOrder":197,"amtMinSellOrder":204,"eCurrency":1,` +
				`"cBuyOrders":500,"cSellOrders":300,` +
				`"rgCompactBuyOrders":[197,2,196,5],"rgCompactSellOrders":[204,3,205,7]}}`))
		case r.URL.Path == "/market/pricehistory/":
			sawPriceHistory = true
			if got := r.URL.Query().Get("market_hash_name"); got != "Test Item" {
				t.Errorf("market_hash_name=%q, want Test Item", got)
			}
			w.Header().Set("Content-Type", "application/json")
			// Three hourly buckets; the trailing-24h window covers all of
			// them, and the median comes from the newest one.
			_, _ = w.Write([]byte(`{"success":true,"prices":[` +
				`["Jul 09 2026 20: +0",1.90,"11"],` +
				`["Jul 10 2026 22: +0",1.95,"12"],` +
				`["Jul 10 2026 23: +0",2.05,"30"]]}`))
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	d, err := c.GetMarketItemPageData(context.Background(), 440, "Test Item")
	if err != nil {
		t.Fatalf("GetMarketItemPageData: %v", err)
	}
	if !sawOrderbook || !sawPriceHistory {
		t.Fatalf("endpoints hit: orderbook=%v pricehistory=%v", sawOrderbook, sawPriceHistory)
	}
	if d.HighestBuyCents != 197 || d.LowestSellCents != 204 {
		t.Errorf("spread = %d/%d, want 197/204", d.HighestBuyCents, d.LowestSellCents)
	}
	if d.BuyOrderCount != 500 || d.SellOrderCount != 300 {
		t.Errorf("counts = %d/%d, want 500/300", d.BuyOrderCount, d.SellOrderCount)
	}
	if len(d.BuyOrders) != 2 || d.BuyOrders[0].PriceCents != 197 || d.BuyOrders[0].Count != 2 {
		t.Errorf("unexpected BuyOrders: %+v", d.BuyOrders)
	}
	if len(d.SellOrders) != 2 || d.SellOrders[1].PriceCents != 205 || d.SellOrders[1].Count != 7 {
		t.Errorf("unexpected SellOrders: %+v", d.SellOrders)
	}
	if d.Currency != 1 {
		t.Errorf("currency = %d, want 1", d.Currency)
	}
	if d.MedianPriceCents != 205 {
		t.Errorf("median = %d, want 205", d.MedianPriceCents)
	}
	// The Jul 09 20:00 bucket is older than 24h before the last (Jul 10
	// 23:00) bucket, so only the two Jul 10 buckets count.
	if d.Volume24h != 42 {
		t.Errorf("volume24h = %d, want 42", d.Volume24h)
	}
	if d.PriceIncrement != 1 || d.FeeMinimum != 1 {
		t.Errorf("increment/feeMin = %d/%d, want 1/1", d.PriceIncrement, d.FeeMinimum)
	}
}

func TestGetMarketItemPageDataNoHistory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/market/orderbook":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"data":{` +
				`"amtMaxBuyOrder":100,"amtMinSellOrder":110,"eCurrency":37,` +
				`"cBuyOrders":1,"cSellOrders":1,` +
				`"rgCompactBuyOrders":[100,1],"rgCompactSellOrders":[110,1]}}`))
		case r.URL.Path == "/market/pricehistory/":
			// The classic endpoint is login-gated; anonymous sessions get
			// a bare array. History must degrade to zero, not fail the fetch.
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[]`))
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	d, err := c.GetMarketItemPageData(context.Background(), 440, "Test Item")
	if err != nil {
		t.Fatalf("GetMarketItemPageData: %v", err)
	}
	if d.LowestSellCents != 110 || d.HighestBuyCents != 100 {
		t.Errorf("spread = %d/%d, want 100/110", d.HighestBuyCents, d.LowestSellCents)
	}
	if d.MedianPriceCents != 0 || d.Volume24h != 0 {
		t.Errorf("history = %d/%d, want 0/0 when pricehistory unavailable", d.MedianPriceCents, d.Volume24h)
	}
	// KZT (37): whole-tenge increment and the empirical 500 fee floor.
	if d.PriceIncrement != 100 || d.FeeMinimum != 500 {
		t.Errorf("increment/feeMin = %d/%d, want 100/500", d.PriceIncrement, d.FeeMinimum)
	}
}

// TestDecodeOrderbookEnvelope covers both envelopes Steam has shipped on
// the queryAction route, plus the malformed shapes that must fail rather
// than decode to a zeroed book. The 2026-08-13 change added an outer
// "data" wrapper, which the previous fixed-path decode read as a present
// but empty state.
func TestDecodeOrderbookEnvelope(t *testing.T) {
	const state = `{"amtMaxBuyOrder":11,"amtMinSellOrder":13,"eCurrency":1,` +
		`"cBuyOrders":40,"cSellOrders":20,` +
		`"rgCompactBuyOrders":[11,4,10,6],"rgCompactSellOrders":[13,2,14,8]}`

	tests := []struct {
		name          string
		body          string
		wantErr       string
		wantNotListed bool // the error must be ErrMarketItemNotListed itself
		wantBuy       int  // 0 when an error is expected
		wantSell      int  // 0 = don't check
	}{
		{
			name:    "legacy flat envelope",
			body:    `{"success":true,"data":` + state + `}`,
			wantBuy: 11,
		},
		{
			name:    "wrapped envelope (since 2026-08-13)",
			body:    `{"data":{"success":true,"data":` + state + `}}`,
			wantBuy: 11,
		},
		{
			name:    "state at the root, no envelope at all",
			body:    state,
			wantBuy: 11,
		},
		{
			name:    "integer success is accepted like a bool",
			body:    `{"data":{"success":1,"data":` + state + `}}`,
			wantBuy: 11,
		},
		{
			// A real item with no orders on either side: the keys are
			// present, so this is the state, and the caller gets a zeroed
			// book to interpret rather than a fetch error.
			name:    "empty but well-formed book decodes to zeros",
			body:    `{"success":true,"data":{"amtMaxBuyOrder":0,"amtMinSellOrder":0,"eCurrency":1,"cBuyOrders":0,"cSellOrders":0,"rgCompactBuyOrders":[],"rgCompactSellOrders":[]}}`,
			wantBuy: 0,
		},
		{
			// Steam spells a missing buy side as null, not 0, on a book
			// with sells only. encoding/json leaves the int at zero, which
			// must stay true if the field type ever changes.
			name:     "no-buy-side book: amtMaxBuyOrder is null (observed 2026-09-18)",
			body:     `{"data":{"success":true,"data":{"amtMaxBuyOrder":null,"amtMinSellOrder":25,"eCurrency":1,"cBuyOrders":0,"cSellOrders":3,"rgCompactBuyOrders":[],"rgCompactSellOrders":[25,1,27,2]}}}`,
			wantBuy:  0,
			wantSell: 25,
		},
		{
			name:          "explicit failure",
			body:          `{"success":false,"data":null}`,
			wantErr:       "no market order book",
			wantNotListed: true,
		},
		{
			// The shape Steam actually returns for a name it does not
			// list: HTTP 200, nested, no reason code.
			name:          "nested explicit failure",
			body:          `{"data":{"success":false}}`,
			wantErr:       "no market order book",
			wantNotListed: true,
		},
		{
			// The regression guard: an envelope carrying none of the
			// state's keys must never decode to an all-zero book, because
			// a caller would price against it instead of skipping.
			name:    "wrapper with no state anywhere",
			body:    `{"success":true,"data":{"success":true,"data":{"unrelated":1}}}`,
			wantErr: `orderbook response missing data: body={"success":true,"data":{"success":true,"data":{"unrelated":1}}}`,
		},
		{
			name:    "not json",
			body:    `<!DOCTYPE html><html></html>`,
			wantErr: "decode orderbook response",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeOrderbookEnvelope([]byte(tt.body))
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("decodeOrderbookEnvelope: want error %q, got state %+v", tt.wantErr, got)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				if got := errors.Is(err, ErrMarketItemNotListed); got != tt.wantNotListed {
					t.Fatalf("errors.Is(err, ErrMarketItemNotListed) = %v, want %v (err = %v)", got, tt.wantNotListed, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("decodeOrderbookEnvelope: %v", err)
			}
			if got.AmtMaxBuyOrder != tt.wantBuy {
				t.Errorf("amtMaxBuyOrder = %d, want %d", got.AmtMaxBuyOrder, tt.wantBuy)
			}
			if tt.wantSell != 0 && got.AmtMinSellOrder != tt.wantSell {
				t.Errorf("amtMinSellOrder = %d, want %d", got.AmtMinSellOrder, tt.wantSell)
			}
			if tt.wantBuy == 0 {
				return
			}
			if got.AmtMinSellOrder != 13 || got.CBuyOrders != 40 || got.CSellOrders != 20 {
				t.Errorf("unexpected state: %+v", got)
			}
			if len(got.RgCompactBuy) != 4 || len(got.RgCompactSell) != 4 {
				t.Errorf("compact pairs not carried through: %+v", got)
			}
		})
	}
}

// TestGetMarketItemPageDataWrappedEnvelope proves the whole fetch path —
// not just the decoder — survives the wrapped envelope, since that is
// what production actually calls.
func TestGetMarketItemPageDataWrappedEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/market/orderbook":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"success":true,"data":{` +
				`"amtMaxBuyOrder":21,"amtMinSellOrder":25,"eCurrency":1,` +
				`"cBuyOrders":300,"cSellOrders":40,` +
				`"rgCompactBuyOrders":[21,1,20,7],"rgCompactSellOrders":[25,60,26,2]}}}`))
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	d, err := c.GetMarketItemPageData(context.Background(), 440, "Test Item")
	if err != nil {
		t.Fatalf("GetMarketItemPageData: %v", err)
	}
	if d.HighestBuyCents != 21 || d.LowestSellCents != 25 {
		t.Errorf("spread = %d/%d, want 21/25", d.HighestBuyCents, d.LowestSellCents)
	}
	if len(d.BuyOrders) != 2 || len(d.SellOrders) != 2 {
		t.Fatalf("tiers = %d buy / %d sell, want 2/2", len(d.BuyOrders), len(d.SellOrders))
	}
	if d.SellOrders[0].PriceCents != 25 || d.SellOrders[0].Count != 60 {
		t.Errorf("cheapest ask = %+v, want {25 60}", d.SellOrders[0])
	}
}

// TestGetMarketOrderBookSkipsPriceHistory pins the whole reason this
// method exists beside GetMarketItemPageData: it must not touch
// /market/pricehistory/, which is login-gated and heavily rate-limited,
// and which a caller polling many items would otherwise hit once per
// item forever.
func TestGetMarketOrderBookSkipsPriceHistory(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path != "/market/orderbook" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if got := r.Header.Get("x-valve-request-type"); got != "queryAction" {
			t.Errorf("x-valve-request-type = %q, want queryAction", got)
		}
		if got := r.URL.Query().Get("qp"); got != `[440,"Earbuds"]` {
			t.Errorf("qp = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"success":true,"data":{"amtMaxBuyOrder":11,` +
			`"amtMinSellOrder":13,"eCurrency":1,"cBuyOrders":40,"cSellOrders":20,` +
			`"rgCompactBuyOrders":[11,4,10,6],"rgCompactSellOrders":[13,2,14,8]}}}`))
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	got, err := c.GetMarketOrderBook(context.Background(), 440, "Earbuds")
	if err != nil {
		t.Fatalf("GetMarketOrderBook: %v", err)
	}
	if got.HighestBuyCents != 11 || got.LowestSellCents != 13 || got.Currency != 1 {
		t.Errorf("unexpected book: %+v", got)
	}
	if got.BuyOrderCount != 40 || got.SellOrderCount != 20 {
		t.Errorf("counts not carried: %+v", got)
	}
	// Not fetched, and SAID to be not fetched. Zero is a legal median, so the
	// flag is what a caller must read; asserting only the zeros would pass
	// just as well against a book that really had traded at zero.
	if got.HasPriceHistory {
		t.Error("HasPriceHistory should be false when the history was never fetched")
	}
	if got.MedianPriceCents != 0 || got.Volume24h != 0 {
		t.Errorf("history should be untouched, got median=%d volume=%d", got.MedianPriceCents, got.Volume24h)
	}
	if len(paths) != 1 || paths[0] != "/market/orderbook" {
		t.Errorf("expected exactly one request to /market/orderbook, got %v", paths)
	}
}

// TestGetMarketOrderBookNotListed pins that a name Steam does not list
// surfaces as the sentinel, so a caller can tell "no such market" from
// "the endpoint is broken" without matching on a message.
func TestGetMarketOrderBookNotListed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"success":false}}`))
	}))
	defer srv.Close()

	c := newTestCommunity(t, srv.URL)
	c.httpClient.Transport = rewriteHostTransport(srv)

	_, err := c.GetMarketOrderBook(context.Background(), 440, "Not A Real Item")
	if !errors.Is(err, ErrMarketItemNotListed) {
		t.Fatalf("err = %v, want ErrMarketItemNotListed", err)
	}
}
