package client

import (
	"context"
	"net/http"
	"time"

	log "github.com/sirupsen/logrus"
)

// gatewayRetryWaits are the pauses before asking again while a proxy answers
// that Home Assistant is down or still starting.
var gatewayRetryWaits = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

func isGatewayStatus(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

// retryGateway runs attempt again while it reports a gateway status. Only pass
// attempts that change nothing in Home Assistant.
func retryGateway(ctx context.Context, attempt func() (status int, err error)) error {
	for i := 0; ; i++ {
		status, err := attempt()
		if !isGatewayStatus(status) || i == len(gatewayRetryWaits) {
			return err
		}
		log.WithFields(log.Fields{"status": status, "wait": gatewayRetryWaits[i]}).Debug("Retrying after gateway error")
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(gatewayRetryWaits[i]):
		}
	}
}
