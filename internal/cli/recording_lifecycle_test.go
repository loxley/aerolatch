package cli

import (
	"context"
	"errors"
	"testing"
)

func TestFinishRecordingExit(t *testing.T) {
	closeErr := errors.New("close failed")
	writeErr := errors.New("run failed")
	incompleteErr := errors.New("incomplete close failed")
	var cleanCalls, incompleteCalls int
	clean := func() error { cleanCalls++; return closeErr }
	incomplete := func() error { incompleteCalls++; return incompleteErr }
	reset := func() { cleanCalls, incompleteCalls = 0, 0 }

	reset()
	if err := finishRecordingExit(nil, func() error { cleanCalls++; return nil }, func() error { incompleteCalls++; return nil }); err != nil || cleanCalls != 1 || incompleteCalls != 0 {
		t.Fatalf("clean exit = %v, calls=%d/%d", err, cleanCalls, incompleteCalls)
	}
	reset()
	if err := finishRecordingExit(nil, clean, incomplete); !errors.Is(err, closeErr) || cleanCalls != 1 || incompleteCalls != 0 {
		t.Fatalf("clean exit close failure = %v, calls=%d/%d", err, cleanCalls, incompleteCalls)
	}
	reset()
	if err := finishRecordingExit(context.Canceled, func() error { cleanCalls++; return nil }, func() error { incompleteCalls++; return nil }); !errors.Is(err, context.Canceled) || cleanCalls != 1 || incompleteCalls != 0 {
		t.Fatalf("cancelled exit = %v, calls=%d/%d", err, cleanCalls, incompleteCalls)
	}
	reset()
	err := finishRecordingExit(context.Canceled, clean, incomplete)
	if !errors.Is(err, closeErr) || errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled exit close failure must surface as a real error: %v", err)
	}
	if cleanCalls != 1 || incompleteCalls != 0 {
		t.Fatalf("cancelled close calls=%d/%d", cleanCalls, incompleteCalls)
	}
	reset()
	if err := finishRecordingExit(writeErr, clean, func() error { incompleteCalls++; return nil }); !errors.Is(err, writeErr) || cleanCalls != 0 || incompleteCalls != 1 {
		t.Fatalf("failed exit = %v, calls=%d/%d", err, cleanCalls, incompleteCalls)
	}
	reset()
	err = finishRecordingExit(writeErr, clean, incomplete)
	if !errors.Is(err, writeErr) || !errors.Is(err, incompleteErr) || cleanCalls != 0 || incompleteCalls != 1 {
		t.Fatalf("failed exit close failure = %v, calls=%d/%d", err, cleanCalls, incompleteCalls)
	}
}
