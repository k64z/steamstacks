package steamclient

import (
	"context"
	"fmt"

	"github.com/k64z/steamstacks/protocol"
	"google.golang.org/protobuf/proto"
)

// RequestFreeLicense claims the free licenses for the given app IDs, the way
// the Steam client does when you install a free-to-play game.
//
// It returns the app IDs Steam actually granted, which is not necessarily what
// was asked for: an app the account already owns is answered with OK and an
// empty grant list, so callers wanting "does it own this now" should treat an
// empty result as success rather than as a refusal.
//
// This matters before talking to a game coordinator. A free-to-play app the
// account holds no license for will complete a CM logon and appear in-game
// quite happily, and then the GC simply never answers the hello — the failure
// surfaces as a timeout somewhere unrelated rather than as a missing license.
//
// Give ctx a deadline. Steam is under no obligation to answer, and there is no
// error when it doesn't: without one this blocks for as long as the connection
// lives.
func (c *Client) RequestFreeLicense(ctx context.Context, appIDs []uint32) ([]uint32, error) {
	// Installed before the send, or a fast response could arrive on readLoop
	// before there is anything listening for it.
	responseCh := c.expectEMsg(EMsgClientRequestFreeLicenseResp)

	body, err := proto.Marshal(&protocol.CMsgClientRequestFreeLicense{
		Appids: appIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal RequestFreeLicense: %w", err)
	}

	if err := c.sendPacket(ctx, EMsgClientRequestFreeLicense, nil, body); err != nil {
		return nil, fmt.Errorf("send RequestFreeLicense: %w", err)
	}

	pkt, err := c.awaitPacket(ctx, responseCh)
	if err != nil {
		return nil, fmt.Errorf("wait for RequestFreeLicense response: %w", err)
	}

	var resp protocol.CMsgClientRequestFreeLicenseResponse
	if err := proto.Unmarshal(pkt.Body, &resp); err != nil {
		return nil, fmt.Errorf("unmarshal RequestFreeLicense response: %w", err)
	}

	if resp.GetEresult() != 1 {
		return nil, fmt.Errorf("RequestFreeLicense failed: eresult=%d", resp.GetEresult())
	}

	return resp.GetGrantedAppids(), nil
}
