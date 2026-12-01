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

	"github.com/EfraHdz-git/owlid/internal/bundles"
	"github.com/EfraHdz-git/owlid/internal/gateway"
)

// catalogRefresh is how often the daemon asks the hub whether the company
// catalog or context changed (a 204 when it did not).
var catalogRefresh = 30 * time.Second

// fetchVersioned GETs path?known=<known> into out; it reports false on 204.
func (c *Client) fetchVersioned(ctx context.Context, path string, known int, out any) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.link.URL+path+"?known="+strconv.Itoa(known), nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+c.link.Token)
	res, err := c.http.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusNoContent:
		return false, nil
	case http.StatusOK:
		return true, json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
	}
	return false, fmt.Errorf("hub %s: status %d", path, res.StatusCode)
}

// FetchCatalog returns the company catalog for this device's owner, or nil
// when it is still at version known.
func (c *Client) FetchCatalog(ctx context.Context, known int) (*gateway.CompanyCatalog, error) {
	var cat gateway.CompanyCatalog
	if ok, err := c.fetchVersioned(ctx, "/device/v1/catalog", known, &cat); !ok || err != nil {
		return nil, err
	}
	return &cat, nil
}

// FetchContext returns the company context bundles, or nil when unchanged.
func (c *Client) FetchContext(ctx context.Context, known int) (*bundles.Context, error) {
	var bc bundles.Context
	if ok, err := c.fetchVersioned(ctx, "/device/v1/context", known, &bc); !ok || err != nil {
		return nil, err
	}
	return &bc, nil
}

// WatchCatalog applies the company catalog and context now and whenever
// they change.
func (c *Client) WatchCatalog(ctx context.Context, log *slog.Logger, apply func(gateway.CompanyCatalog), applyContext func(bundles.Context)) {
	known, knownCtx := -1, -1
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
		bc, err := c.FetchContext(ctx, knownCtx)
		switch {
		case err != nil:
			log.Warn("company context not refreshed", "err", err)
		case bc != nil && applyContext != nil:
			knownCtx = bc.Version
			applyContext(*bc)
			log.Info("company context applied", "version", bc.Version, "bundles", len(bc.Bundles))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(catalogRefresh):
		}
	}
}
