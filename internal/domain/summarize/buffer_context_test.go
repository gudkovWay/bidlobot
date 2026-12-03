package summarize

import (
	"testing"
)

func TestBuffer_ContextCentersOnTarget(t *testing.T) {
	b := NewBuffer(BufferConfig{MaxPerChat: 10})
	for i := 1; i <= 5; i++ {
		b.Record(1, e(i, "message"))
	}

	got := b.Context(1, 3, 1)
	if len(got) != 3 || got[0].MsgID != 2 || got[1].MsgID != 3 || got[2].MsgID != 4 {
		t.Fatalf("context = %+v, want message IDs 2,3,4", got)
	}
	if missing := b.Context(1, 99, 2); missing != nil {
		t.Fatalf("missing target context = %+v, want nil", missing)
	}
}
