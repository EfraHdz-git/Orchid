package hubclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/EfraHdz-git/owlid/internal/gateway"
)

// catalogRefresh is how often the daemon asks the hub whether the company
// catalog changed (a 204 when it did not).
var catalogRefresh = 30 * time.Second

// FetchCatalog returns the company catalog for this device's owner, or nil
// when it is still at version known.
func (c *Client) FetchCatalog(ctx context.Context, known int) (*gateway.CompanyCatalog, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.link.URL+"/device/v1/catalog?known="+strconv.Itoa(known), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.link.Token)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusNoContent:
		return nil, nil
	case http.StatusOK:
		var cat gateway.CompanyCatalog
		return &cat, json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&cat)
	}
	return nil, fmt.Errorf("hub catalog: status %d", res.StatusCode)
}

// WatchCatalog applies the company catalog now and whenever it changes.
func (c *Client) WatchCatalog(ctx context.Context, log *slog.Logger, apply func(gateway.CompanyCatalog)) {
	known := -1
	for {
		cat, err := c.FetchCatalog(ctx, known)
		switch {
		case err != nil:
			log.Warn("company catalog not refreshed", "err", err)
		case cat != nil:
			known = cat.Version
			apply(*cat)
			log.Info("company catalog applied", "version", cat.Version, "servers", len(cat.Servers))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(catalogRefresh):
		}
	}
}
