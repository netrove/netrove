package versions

import (
	"context"
	"fmt"

	udiff "github.com/aymanbagabas/go-udiff"
)

// Diff compares two versions of one device.
type Diff struct {
	From, To *Version
	// Unified is a unified diff with three lines of context, empty when
	// the versions are identical.
	Unified      string
	LinesAdded   int64
	LinesRemoved int64
}

// Diff compares version from with version to of device. Numbers follow Get,
// so Diff(ctx, d, -2, -1) shows the latest change.
func (s *Store) Diff(ctx context.Context, device string, from, to int64) (*Diff, error) {
	a, err := s.Get(ctx, device, from)
	if err != nil {
		return nil, fmt.Errorf("version %d of %s: %w", from, device, err)
	}
	b, err := s.Get(ctx, device, to)
	if err != nil {
		return nil, fmt.Errorf("version %d of %s: %w", to, device, err)
	}
	oldText, err := s.Content(ctx, a)
	if err != nil {
		return nil, err
	}
	newText, err := s.Content(ctx, b)
	if err != nil {
		return nil, err
	}
	label := func(v *Version) string { return fmt.Sprintf("%s@%d", v.Device, v.Number) }
	text, added, removed := diffText(oldText, newText, label(a), label(b), udiff.DefaultContextLines)
	return &Diff{From: a, To: b, Unified: text, LinesAdded: added, LinesRemoved: removed}, nil
}

// diffText returns the unified diff of two texts and how many lines were
// added and removed. With contextLines 0 only the counts are meaningful.
func diffText(oldText, newText, oldLabel, newLabel string, contextLines int) (string, int64, int64) {
	if oldText == newText {
		return "", 0, 0
	}
	edits := udiff.Lines(oldText, newText)
	u, err := udiff.ToUnifiedDiff(oldLabel, newLabel, oldText, edits, contextLines)
	if err != nil {
		// Lines produces valid edits for its own input, so this is a bug.
		panic(fmt.Sprintf("versions: diff: %v", err))
	}
	var added, removed int64
	for _, h := range u.Hunks {
		for _, l := range h.Lines {
			switch l.Kind {
			case udiff.Insert:
				added++
			case udiff.Delete:
				removed++
			}
		}
	}
	return u.String(), added, removed
}
