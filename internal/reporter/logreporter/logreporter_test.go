// SPDX-License-Identifier: AGPL-3.0-or-later

package logreporter

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

var _ provider.Reporter = (*Reporter)(nil)

func machine() core.Machine {
	return core.Machine{Ref: core.MachineRef{Kind: core.KindDevice, ID: 7}, Name: "node-test-01"}
}

func newLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func TestName(t *testing.T) {
	if got := New(nil).Name(); got != "log" {
		t.Errorf("Name() = %q, want log", got)
	}
}

func TestReportLogsEventAndMachine(t *testing.T) {
	var buf bytes.Buffer
	r := New(newLogger(&buf))
	at := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	note, err := r.Report(context.Background(), machine(),
		provider.Result{Event: provider.EventSuccess, Message: "installed", At: at})
	if err != nil || note != "" {
		t.Fatalf("Report = %q, %v; want empty note and nil", note, err)
	}
	out := buf.String()
	for _, want := range []string{"event=success", "machine=node-test-01", "kind=device", "id=7", "message_bytes=9"} {
		if !strings.Contains(out, want) {
			t.Errorf("log line lacks %q: %s", want, out)
		}
	}
}

func TestReportLogsTheMAC(t *testing.T) {
	var buf bytes.Buffer
	_, err := New(newLogger(&buf)).Report(context.Background(), machine(), provider.Result{
		Event: provider.EventSuccess,
		MAC:   net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); !strings.Contains(out, "mac=02:00:00:00:00:01") {
		t.Errorf("log line lacks the MAC: %s", out)
	}
}

func TestReportFailureLogsAtWarning(t *testing.T) {
	var buf bytes.Buffer
	_, err := New(newLogger(&buf)).Report(context.Background(), machine(),
		provider.Result{Event: provider.EventFailure, Message: "disk error"})
	if err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "event=failure") {
		t.Errorf("failure not logged at warning level: %s", out)
	}
}

func TestReportNeverLogsTheMessageText(t *testing.T) {
	var buf bytes.Buffer
	// A machine could echo the report command it was shown, token included. The reporter does
	// not filter such text, it never writes it: only the length is logged.
	msg := "curl -d mac=02:00:00:00:00:01 -d token=AbCdEfGhIjKlMnOpQrStUvWxYz0123456789_-AbCdE result=success"
	_, err := New(newLogger(&buf)).Report(context.Background(), machine(),
		provider.Result{Event: provider.EventStarted, Message: msg})
	if err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.Contains(out, "AbCdEfGhIjKlMnOpQrStUvWxYz") || strings.Contains(out, "token=") || strings.Contains(out, "curl") {
		t.Errorf("message text reached the log: %s", out)
	}
	if !strings.Contains(out, "message_bytes="+strconv.Itoa(len(msg))) {
		t.Errorf("message length missing: %s", out)
	}
}

func TestReportCannotForgeLogLines(t *testing.T) {
	var buf bytes.Buffer
	_, err := New(newLogger(&buf)).Report(context.Background(), machine(),
		provider.Result{Event: provider.EventStarted + "\nlevel=ERROR forged", Message: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(buf.String(), "\n") != 1 || strings.Contains(buf.String(), " level=ERROR forged") {
		t.Errorf("event text split or forged the log: %q", buf.String())
	}
}

func TestReportContextCancelled(t *testing.T) {
	var buf bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(newLogger(&buf)).Report(ctx, machine(), provider.Result{Event: provider.EventStarted}); err == nil {
		t.Error("cancelled context: want an error")
	}
	if buf.Len() != 0 {
		t.Errorf("logged despite cancelled context: %s", buf.String())
	}
}

func TestNilLoggerFallsBackToDefault(t *testing.T) {
	if _, err := New(nil).Report(context.Background(), machine(), provider.Result{Event: provider.EventStarted}); err != nil {
		t.Errorf("nil logger: %v", err)
	}
}
