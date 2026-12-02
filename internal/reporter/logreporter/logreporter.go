// SPDX-License-Identifier: AGPL-3.0-or-later

// Package logreporter is a reporter that writes the outcome of an installation to the log. It is
// the reporter that is always safe to run: it needs no external system.
//
// The free text a machine sends with its report is never written, only its length. A machine
// could echo the command it was shown, token included, and filtering secrets out of free text
// by pattern is unreliable; not writing the text leaves nothing to filter.
package logreporter

import (
	"context"
	"log/slog"

	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

// Reporter logs results.
type Reporter struct {
	log *slog.Logger
}

// New returns a log reporter. A nil logger means slog.Default().
func New(log *slog.Logger) *Reporter {
	if log == nil {
		log = slog.Default()
	}
	return &Reporter{log: log}
}

// Name returns "log".
func (*Reporter) Name() string { return "log" }

// Report writes one log record: warning level for a failure, info otherwise. It returns an
// empty note, so nothing is added to the inventory journal.
func (r *Reporter) Report(ctx context.Context, m core.Machine, res provider.Result) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	level := slog.LevelInfo
	if res.Event == provider.EventFailure {
		level = slog.LevelWarn
	}
	r.log.LogAttrs(ctx, level, "installation report",
		slog.String("event", res.Event),
		slog.String("machine", m.Name),
		slog.String("kind", string(m.Ref.Kind)),
		slog.Int64("id", m.Ref.ID),
		slog.String("mac", res.MAC.String()),
		slog.Time("at", res.At),
		slog.Int("message_bytes", len(res.Message)),
	)
	return "", nil
}
