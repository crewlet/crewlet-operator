package sandboxd

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/crewlet/crewlet-operator/internal/boxaccount"
	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// Reporter keeps each account's report where the operator reads it.
type Reporter interface {
	// Reports are every account's report as last written, which a service
	// that restarts carries the totals on from.
	Reports(ctx context.Context) (map[string]boxaccount.Report, error)
	// Report writes account's report.
	Report(ctx context.Context, account string, r *boxaccount.Report) error
	// Remove removes account's report; nil where there is none.
	Remove(ctx context.Context, account string) error
}

// Load carries every account's totals on from reporter, each to the account
// of its UID alone. The next sweep removes the report of an account the
// service no longer has.
func (s *Server) Load(ctx context.Context, reporter Reporter) error {
	reports, err := reporter.Reports(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.totals == nil {
		s.totals = map[string]*accountTotals{}
	}
	for account, r := range reports {
		s.totals[account] = &accountTotals{uid: r.UID, Totals: r.Totals}
	}
	return nil
}

// Sweep reads every account's boxes once: it removes the pods of boxes that
// ended on their own and each box no request has touched for its lease,
// counts the seconds each box existed since the last sweep, and reports each
// account; then it drops what it holds of every account it no longer has. A
// box first seen counts as touched now. It returns every failure and goes on
// past each.
func (s *Server) Sweep(ctx context.Context, since time.Duration, reporter Reporter) error {
	var failed []error
	accounts := s.Accounts.All()
	for _, account := range accounts {
		if err := s.Cluster.RemoveEnded(ctx, account.Settings.BoxesNamespace); err != nil {
			failed = append(failed, err)
		}
		listed := s.now()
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
		totals := s.totalsOf(account)
		boxNow := map[string]bool{}
		for i := range boxes {
			b := &boxes[i]
			boxNow[key(b.Namespace, b.ID)] = true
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
		// A box the listing no longer holds is gone; one touched since the
		// listing began may be one made meanwhile.
		maps.DeleteFunc(s.touched, func(k string, at time.Time) bool {
			ns, _, _ := strings.Cut(k, "/")
			return ns == account.Settings.BoxesNamespace && !boxNow[k] && at.Before(listed)
		})
		report := &boxaccount.Report{UID: account.UID, ReportedAt: now, Boxes: len(boxes) - len(lapsed), Paused: paused,
			MaxBoxes: account.Settings.MaxBoxes, Tokens: slices.Sorted(maps.Keys(account.Digests)), Totals: *totals}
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
	failed = append(failed, s.prune(ctx, accounts, reporter))
	return errors.Join(failed...)
}

// prune drops what the service holds of every account but those it has: the
// count of its boxes, which would otherwise hold their places under MaxBoxes
// for good, the touches of its boxes, its totals and its report. A create
// under way keeps its place until it gives it up.
func (s *Server) prune(ctx context.Context, accounts []*boxaccount.Account, reporter Reporter) error {
	names, namespaces := map[string]bool{}, map[string]bool{}
	for _, a := range accounts {
		names[a.Name], namespaces[a.Settings.BoxesNamespace] = true, true
	}
	s.mu.Lock()
	maps.DeleteFunc(s.counts, func(name string, _ int) bool { return !names[name] })
	maps.DeleteFunc(s.making, func(name string, n int) bool { return !names[name] && n == 0 })
	maps.DeleteFunc(s.touched, func(k string, _ time.Time) bool {
		ns, _, _ := strings.Cut(k, "/")
		return !namespaces[ns]
	})
	gone := map[string]*accountTotals{}
	for name, t := range s.totals {
		if !names[name] {
			gone[name] = t
		}
	}
	s.mu.Unlock()
	var failed []error
	for name, t := range gone {
		if reporter != nil {
			if err := reporter.Remove(ctx, name); err != nil {
				failed = append(failed, err)
				continue
			}
		}
		s.mu.Lock()
		if s.totals[name] == t {
			delete(s.totals, name)
		}
		s.mu.Unlock()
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
