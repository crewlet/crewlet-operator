package sandboxd

import (
	"context"
	"errors"
	"time"

	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// Report is what the service says of one account: its boxes now, and its
// totals, written on every sweep for the operator to copy onto the Company's
// status.
type Report struct {
	// ReportedAt is when the service wrote it: a report that stops moving is
	// a service that stopped serving the account.
	ReportedAt time.Time `json:"reportedAt"`
	// Boxes are the account's boxes now, Paused how many of them are paused,
	// and MaxBoxes how many it may have.
	Boxes    int   `json:"boxes"`
	Paused   int   `json:"paused"`
	MaxBoxes int32 `json:"maxBoxes"`
	Totals
}

// Reporter keeps each account's report where the operator reads it.
type Reporter interface {
	// Totals are every account's totals as last reported, which a service
	// that restarts carries on from.
	Totals(ctx context.Context) (map[string]Totals, error)
	// Report writes account's report.
	Report(ctx context.Context, account string, r *Report) error
}

// Load carries every account's totals on from reporter.
func (s *Server) Load(ctx context.Context, reporter Reporter) error {
	totals, err := reporter.Totals(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for account, t := range totals {
		*s.totalsOf(account) = t
	}
	return nil
}

// Sweep reads every account's boxes once: it removes the pods of boxes that
// ended on their own and each box no request has touched for its lease, counts the seconds each box existed since the
// last sweep, and reports each account. A box first seen counts as touched
// now. It returns the first failure and goes on past it.
func (s *Server) Sweep(ctx context.Context, since time.Duration, reporter Reporter) error {
	var failed []error
	for _, account := range s.Accounts.All() {
		if err := s.Cluster.RemoveEnded(ctx, account.Settings.BoxesNamespace); err != nil {
			failed = append(failed, err)
		}
		boxes, err := s.Cluster.Boxes(ctx, account.Settings.BoxesNamespace)
		if err != nil {
			failed = append(failed, err)
			continue
		}
		now := s.now()
		var lapsed []Box
		paused := 0
		s.mu.Lock()
		if s.touched == nil {
			s.touched = map[string]time.Time{}
		}
		if s.counts == nil {
			s.counts, s.making = map[string]int{}, map[string]int{}
		}
		s.counts[account.Name] = len(boxes)
		totals := s.totalsOf(account.Name)
		for i := range boxes {
			b := &boxes[i]
			if b.State == boxproto.StatePaused {
				paused++
			}
			existed := min(since, now.Sub(b.Created))
			totals.BoxSeconds += int64(max(existed, 0) / time.Second)
			at, seen := s.touched[key(b.Namespace, b.ID)]
			if !seen {
				s.touched[key(b.Namespace, b.ID)] = now
				continue
			}
			if now.Sub(at) > b.lease() {
				lapsed = append(lapsed, *b)
			}
		}
		report := &Report{ReportedAt: now, Boxes: len(boxes) - len(lapsed), Paused: paused,
			MaxBoxes: account.Settings.MaxBoxes, Totals: *totals}
		s.mu.Unlock()
		for i := range lapsed {
			if err := s.Cluster.RemoveBox(ctx, lapsed[i].Namespace, lapsed[i].ID); err != nil {
				failed = append(failed, err)
				continue
			}
			s.log().Info("removed a box whose lease lapsed", "account", account.Name, "box", lapsed[i].ID)
			s.forget(account.Name, &lapsed[i])
		}
		if reporter != nil {
			if err := reporter.Report(ctx, account.Name, report); err != nil {
				failed = append(failed, err)
			}
		}
	}
	return errors.Join(failed...)
}

// Sweeps sweeps every interval until ctx ends.
func (s *Server) Sweeps(ctx context.Context, interval time.Duration, reporter Reporter) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.Sweep(ctx, interval, reporter); err != nil {
				s.log().Warn("box service sweep failed", "error", err.Error())
			}
		}
	}
}
