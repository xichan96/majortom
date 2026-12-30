package core

import (
	"context"
	"testing"
	"time"

	"github.com/xichan96/cortex/pkg/shell"
)

func TestBackgroundShellRegistryListAndCancel(t *testing.T) {
	mgr := shell.NewBackgroundShellManager()
	t.Cleanup(func() { _ = mgr.Close(context.Background()) })
	reg := newBackgroundShellRegistry()

	bs, err := mgr.Start(context.Background(), t.TempDir(), nil, "sleep 30")
	if err != nil {
		t.Fatal(err)
	}
	reg.register("sess-a", bs.ID, "sleep 30", mgr, bs)
	reg.register("sess-b", "other", "echo hi", mgr, nil)

	list := reg.list("sess-a")
	if len(list) != 1 || list[0].ID != bs.ID || list[0].Status != "running" || list[0].Command != "sleep 30" {
		t.Fatalf("list = %+v", list)
	}
	if got := reg.list("missing"); len(got) != 0 {
		t.Fatalf("list for unknown session = %+v", got)
	}
	if err := reg.cancel("sess-b", bs.ID); err == nil {
		t.Fatal("cancel with wrong session must fail")
	}
	if err := reg.cancel("sess-a", bs.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, ok := mgr.Get(bs.ID); ok {
		t.Fatal("cancelled shell must be removed from the manager")
	}
	list = reg.list("sess-a")
	if len(list) != 1 || list[0].Status != "killed" || list[0].FinishedAt.IsZero() {
		t.Fatalf("after cancel list = %+v", list)
	}
	if err := reg.cancel("sess-a", bs.ID); err == nil {
		t.Fatal("cancelling a finished shell must fail")
	}

	// Finished shells are pruned once they age out of the recent window.
	reg.mu.Lock()
	reg.shells[bs.ID].info.FinishedAt = time.Now().Add(-backgroundShellRecentWindow - time.Second)
	reg.mu.Unlock()
	if got := reg.list("sess-a"); len(got) != 0 {
		t.Fatalf("expired finished shell should be pruned, got %+v", got)
	}
}
