package transport

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLocalCancelledContext(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := lt.List(ctx, "."); !errors.Is(err, context.Canceled) {
		t.Fatalf("List err = %v, want context.Canceled", err)
	}
	if _, err := lt.Stat(ctx, "a.txt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Stat err = %v, want context.Canceled", err)
	}
	if _, err := lt.Read(ctx, "a.txt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Read err = %v, want context.Canceled", err)
	}
	if err := lt.Write(ctx, "b.txt", []byte("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("Write err = %v, want context.Canceled", err)
	}
	if err := lt.Remove(ctx, "a.txt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Remove err = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatalf("cancelled Remove deleted a.txt: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("cancelled Write created b.txt: %v", err)
	}
}

func TestRunWithCtxUnblocksPromptlyOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	defer close(release)

	started := make(chan struct{})
	go func() {
		<-started
		cancel()
	}()

	start := time.Now()
	_, err := runWithCtx(ctx, func() (int, error) {
		close(started)
		<-release
		return 42, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("runWithCtx err = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("runWithCtx took %v to return on cancel", elapsed)
	}
}
