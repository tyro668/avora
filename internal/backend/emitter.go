package backend

import "github.com/tyro668/avora/internal/lmbp"

// ConnectionPhase is local progress only. It never counts as a model delta.
type ConnectionPhase string

const (
	Connecting ConnectionPhase = "connecting"
	Retrying   ConnectionPhase = "retrying"
	Processing ConnectionPhase = "processing"
)

type Emitter struct {
	Connection func(ConnectionPhase)
	Emit       func(lmbp.TaskDelta) error
	// Preview, when set, receives local-only observation chunks (such as CLI
	// thought/reasoning deltas or unvalidated structured-output drafts) for the
	// desktop live-tasks dialog. Never emitted over LMBP or persisted to disk.
	Preview func(kind, text string)
	total   int
}

// PreviewThought reports an explicit reasoning event. Empty text means the
// provider signaled thinking without sharing any preview text.
func (l *Emitter) PreviewThought(s string) {
	if l != nil && l.Preview != nil {
		l.Preview("thought", s)
	}
}

// PreviewRaw emits a local-only raw/unvalidated draft observation chunk.
func (l *Emitter) PreviewRaw(s string) {
	if l != nil && l.Preview != nil && s != "" {
		l.Preview("raw", s)
	}
}

const MaxOutputBytes = 10 << 20

func (l *Emitter) Delta(d lmbp.TaskDelta) error {
	l.total += len(d.Text)
	for _, tc := range d.ToolCalls {
		l.total += len(tc.ID) + len(tc.Type) + len(tc.Function.Arguments) + len(tc.Function.Name)
	}
	if l.total > MaxOutputBytes {
		return Failure("OUTPUT_LIMIT_EXCEEDED")
	}
	for len(d.Text) > 32<<10 {
		n := 32 << 10
		for n > 0 && (d.Text[n]&0xC0) == 0x80 {
			n--
		}
		if n == 0 {
			n = 32 << 10
		}
		if err := l.Emit(lmbp.TaskDelta{Text: d.Text[:n]}); err != nil {
			return err
		}
		d.Text = d.Text[n:]
	}
	if d.Text == "" && len(d.ToolCalls) == 0 {
		return nil
	}
	return l.Emit(d)
}

func (l *Emitter) Text(s string) error { return l.Delta(lmbp.TaskDelta{Text: s}) }
