package daemon

import (
	"context"
	"time"

	"github.com/EfraHdz-git/owlid/internal/stats"
)

// UsageReporter is the hub link's part that takes daily counts.
type UsageReporter interface {
	ReportsOn(ctx context.Context) bool
	ReportUsage(ctx context.Context, days []stats.RepoDay) error
}

// usageEvery is how often daily counts are sent to the hub.
const usageEvery = time.Hour

// usageDays is how far back each report goes (late entries still count).
const usageDays = 8

// ReportUsage sends the last days' counts per repository to the hub every
// hour, while the company has reports on (numbers only, data class D).
func (d *Daemon) ReportUsage(ctx context.Context, c UsageReporter) {
	for {
		if c.ReportsOn(ctx) {
			from := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -(usageDays - 1))
			if entries, err := d.audit.Since(ctx, from); err == nil {
				if days := stats.Daily(entries); len(days) > 0 {
					send, cancel := context.WithTimeout(ctx, 15*time.Second)
					if err := c.ReportUsage(send, days); err != nil {
						d.log.Error("usage not reported", "err", err)
					}
					cancel()
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(usageEvery):
		}
	}
}
