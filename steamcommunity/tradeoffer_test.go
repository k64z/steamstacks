package steamcommunity

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/k64z/steamstacks/steamapi"
	"github.com/k64z/steamstacks/steamid"
)

func TestSendTradeOfferCounter(t *testing.T) {
	tests := []struct {
		name      string
		countered string
	}{
		{"new offer", ""},
		{"counter", "7001"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var form map[string][]string
			var referer string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/tradeoffer/new/send" || r.Method != http.MethodPost {
					http.Error(w, "not found", http.StatusNotFound)
					return
				}
				_ = r.ParseForm()
				form = r.PostForm
				referer = r.Header.Get("Referer")
				_, _ = w.Write([]byte(`{"tradeofferid":"8001","needs_mobile_confirmation":true}`))
			}))
			defer srv.Close()

			c := newTestCommunity(t, srv.URL)
			c.httpClient.Transport = rewriteHostTransport(srv)

			resp, err := c.SendTradeOffer(context.Background(), SendTradeOfferOptions{
				Partner:          steamid.FromSteamID64(76561198000000111),
				ItemsToGive:      []steamapi.TradeAsset{{AppID: 440, ContextID: "2", AssetID: "1"}},
				CounteredOfferID: tt.countered,
			})
			if err != nil {
				t.Fatalf("SendTradeOffer: %v", err)
			}
			if resp.TradeOfferID != "8001" || !resp.NeedsConfirmation {
				t.Errorf("resp = %+v", resp)
			}
			got, present := form["tradeofferid_countered"]
			if tt.countered == "" && present {
				t.Errorf("tradeofferid_countered = %v, want absent", got)
			}
			if tt.countered != "" && (len(got) != 1 || got[0] != tt.countered) {
				t.Errorf("tradeofferid_countered = %v, want [%s]", got, tt.countered)
			}
			if want := "https://steamcommunity.com/tradeoffer/new/?partner=39734383"; referer != want {
				t.Errorf("Referer = %q, want %q", referer, want)
			}
		})
	}
}
