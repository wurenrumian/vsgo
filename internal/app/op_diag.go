package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

// opDiagRecord is one recent operation outcome kept for debugging;
// successes live here only and never enter the error center.
type opDiagRecord struct {
	Op        string
	Stage     string
	Category  string
	Duration  time.Duration
	First     time.Duration
	Err       string
	Cancelled bool
	At        time.Time
}

type opDiagState struct {
	mu        sync.Mutex
	last      map[string]time.Time
	recent    []opDiagRecord
	successes int
	failures  int
}

// opDiagSuppressWindow bounds duplicate cancelled/limited entries
// with the same op+stage key.
const opDiagSuppressWindow = 30 * time.Second

const maxOpDiagRecent = 20

func isOpCancelled(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func firstLine(s string) string {
	if before, _, ok := strings.Cut(s, "\n"); ok {
		return strings.TrimSpace(before)
	}
	return strings.TrimSpace(s)
}

func opDurationString(d time.Duration) string {
	if d < time.Millisecond {
		return "<1ms"
	}
	return d.Round(time.Millisecond).String()
}

// formatOpError builds the one-line summary and the copy-only detail
// (extra lines of a multiline error, e.g. full git stderr).
func formatOpError(op, stage string, start, end time.Time, err error) (summary, detail string, cancelled bool) {
	if err == nil {
		return "", "", false
	}
	cancelled = isOpCancelled(err)
	token := stage
	if cancelled {
		if token == "" || token == "cancelled" {
			token = "cancelled"
		} else {
			token += ": cancelled"
		}
	}
	full := strings.TrimSpace(err.Error())
	summary = fmt.Sprintf("%s: %s: %s (%s)", op, token, firstLine(full), opDurationString(end.Sub(start)))
	if strings.Contains(full, "\n") {
		detail = full
	}
	return summary, detail, cancelled
}

// classifySSHError buckets a dial failure by stage-relevant prefix.
func classifySSHError(err error) string {
	if err == nil {
		return ""
	}
	if isOpCancelled(err) {
		return "cancelled"
	}
	var unk *transport.UnknownHostKeyError
	var mism *transport.HostKeyMismatchError
	if errors.As(err, &unk) || errors.As(err, &mism) {
		return "hostkey"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "host key"):
		return "hostkey"
	case strings.Contains(msg, "ssh: sftp:") || strings.Contains(msg, "sftp:"):
		return "sftp"
	case strings.Contains(msg, "ssh: getwd"):
		return "root"
	case strings.Contains(msg, "authentication") || strings.Contains(msg, "unable to authenticate") ||
		strings.Contains(msg, "permission denied") || strings.Contains(msg, "not authorized"):
		return "auth"
	case strings.Contains(msg, "ssh: dial") || strings.Contains(msg, "dial tcp") ||
		strings.Contains(msg, "connection refused") || strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "connection timed out") || strings.Contains(msg, "i/o timeout") ||
		strings.Contains(msg, "no such host") || strings.Contains(msg, "network is unreachable") ||
		strings.Contains(msg, "broken pipe"):
		return "network"
	case strings.Contains(msg, "root"):
		return "root"
	default:
		return "network"
	}
}

// classifyLSPError buckets an LSP failure: timeout, cancelled,
// unsupported (provider absent / method not found), else exec.
func classifyLSPError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, lsp.ErrUnsupportedNavigation) {
		return "unsupported"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "method not found") || strings.Contains(msg, "-32601"):
		return "unsupported"
	case strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "timed out") || strings.Contains(msg, "timeout"):
		return "timeout"
	case strings.Contains(msg, "context canceled") || strings.Contains(msg, "request canceled"):
		return "cancelled"
	default:
		return "exec"
	}
}

func (a *App) opDiagNoteLocked(r opDiagRecord, ok bool) {
	if a.opDiag.last == nil {
		a.opDiag.last = map[string]time.Time{}
	}
	a.opDiag.recent = append(a.opDiag.recent, r)
	if len(a.opDiag.recent) > maxOpDiagRecent {
		a.opDiag.recent = a.opDiag.recent[len(a.opDiag.recent)-maxOpDiagRecent:]
	}
	if ok {
		a.opDiag.successes++
	} else {
		a.opDiag.failures++
	}
}

func (a *App) recordOpSuccess(op string, start time.Time) {
	now := time.Now()
	a.opDiag.mu.Lock()
	a.opDiagNoteLocked(opDiagRecord{Op: op, Stage: "ok", Duration: now.Sub(start), At: now}, true)
	a.opDiag.mu.Unlock()
}

// recordOpSuccessStage records a success under stage with an optional
// first-result duration (0 when the operation produced no stream).
func (a *App) recordOpSuccessStage(op, stage string, start time.Time, first time.Duration) {
	now := time.Now()
	a.opDiag.mu.Lock()
	a.opDiagNoteLocked(opDiagRecord{Op: op, Stage: stage, Duration: now.Sub(start), First: first, At: now}, true)
	a.opDiag.mu.Unlock()
}

// recordOpError records one diag entry in the error center: summary
// line plus copy-only detail. Cancelled errors are marked cancelled
// and duplicates within the suppress window are dropped.
func (a *App) recordOpError(op, stage string, start time.Time, err error) bool {
	return a.recordOpErrorMode(op, stage, start, err, false)
}

// recordOpErrorLimited additionally suppresses repeats of the same
// op+stage key within the window (polling paths like git status).
func (a *App) recordOpErrorLimited(op, stage string, start time.Time, err error) bool {
	return a.recordOpErrorMode(op, stage, start, err, true)
}

func (a *App) recordOpErrorMode(op, stage string, start time.Time, err error, limited bool) bool {
	if err == nil {
		return false
	}
	now := time.Now()
	summary, detail, cancelled := formatOpError(op, stage, start, now, err)
	category := stage
	if cancelled {
		category = "cancelled"
	}
	if limited || cancelled {
		key := op + "|" + category
		a.opDiag.mu.Lock()
		if a.opDiag.last == nil {
			a.opDiag.last = map[string]time.Time{}
		}
		if last, ok := a.opDiag.last[key]; ok && now.Sub(last) < opDiagSuppressWindow {
			a.opDiag.mu.Unlock()
			return false
		}
		a.opDiag.last[key] = now
		a.opDiagNoteLocked(opDiagRecord{Op: op, Stage: stage, Category: category,
			Duration: now.Sub(start), Err: summary, Cancelled: cancelled, At: now}, false)
		a.opDiag.mu.Unlock()
	} else {
		a.opDiag.mu.Lock()
		a.opDiagNoteLocked(opDiagRecord{Op: op, Stage: stage, Category: category,
			Duration: now.Sub(start), Err: summary, Cancelled: cancelled, At: now}, false)
		a.opDiag.mu.Unlock()
	}
	a.recordErrorDetail(summary, detail)
	return true
}

// recordOpErrorClassified records one classified diag entry: the
// category is the summary token and the full error text is copy-only
// detail, so Copy/Copy All carry it even for single-line errors.
func (a *App) recordOpErrorClassified(op, category string, start time.Time, err error, limited bool) bool {
	if err == nil {
		return false
	}
	now := time.Now()
	full := strings.TrimSpace(err.Error())
	summary := fmt.Sprintf("%s: %s: %s (%s)", op, category, firstLine(full), opDurationString(now.Sub(start)))
	cancelled := category == "cancelled"
	if limited {
		key := op + "|" + category
		a.opDiag.mu.Lock()
		if a.opDiag.last == nil {
			a.opDiag.last = map[string]time.Time{}
		}
		if last, ok := a.opDiag.last[key]; ok && now.Sub(last) < opDiagSuppressWindow {
			a.opDiag.mu.Unlock()
			return false
		}
		a.opDiag.last[key] = now
		a.opDiagNoteLocked(opDiagRecord{Op: op, Stage: category, Category: category,
			Duration: now.Sub(start), Err: summary, Cancelled: cancelled, At: now}, false)
		a.opDiag.mu.Unlock()
	} else {
		a.opDiag.mu.Lock()
		a.opDiagNoteLocked(opDiagRecord{Op: op, Stage: category, Category: category,
			Duration: now.Sub(start), Err: summary, Cancelled: cancelled, At: now}, false)
		a.opDiag.mu.Unlock()
	}
	a.recordErrorDetail(summary, full)
	return true
}

// recordLSPError records one failed/timed-out interactive LSP request
// under "lsp <kind>". Transient kinds and timeout/cancel/unsupported
// repeats are suppressed within the window; explicit navigation exec
// failures are not.
func (a *App) recordLSPError(kind string, start time.Time, err error) bool {
	category := classifyLSPError(err)
	if category == "" {
		return false
	}
	limited := category != "exec" || kind == "hover" || kind == "completion"
	return a.recordOpErrorClassified("lsp "+kind, category, start, err, limited)
}

func (a *App) opDiagRecent() []opDiagRecord {
	a.opDiag.mu.Lock()
	defer a.opDiag.mu.Unlock()
	return append([]opDiagRecord(nil), a.opDiag.recent...)
}

func (a *App) opDiagCounts() (successes, failures int) {
	a.opDiag.mu.Lock()
	defer a.opDiag.mu.Unlock()
	return a.opDiag.successes, a.opDiag.failures
}
