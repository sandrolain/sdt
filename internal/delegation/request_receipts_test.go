package delegation

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestRequestReceiptRecoversLostAcknowledgementAndSerializesRetry(t *testing.T) {
	root := delegationTestRoot(t)
	store := NewStore(root)
	payload := []byte(`{"task_id":"cancel-me"}`)
	accepted, existing, err := store.BeginRequest("request-1", "task.cancel", payload)
	if err != nil || existing || accepted.Status != RequestAccepted {
		t.Fatalf("initial request = %+v, existing=%t, err=%v", accepted, existing, err)
	}
	wantResult := json.RawMessage(`{"status":"cancelled"}`)
	completed, err := store.CompleteRequest("request-1", wantResult)
	if err != nil || completed.Status != RequestComplete {
		t.Fatalf("complete request = %+v, %v", completed, err)
	}

	// The operation committed but its response was lost. A retry resolves to
	// the durable receipt rather than applying a second mutation.
	const callers = 16
	var group sync.WaitGroup
	errs := make(chan error, callers)
	for range callers {
		group.Add(1)
		go func() {
			defer group.Done()
			receipt, existing, err := NewStore(root).BeginRequest("request-1", "task.cancel", payload)
			if err != nil {
				errs <- err
				return
			}
			var result struct {
				Status string `json:"status"`
			}
			if err := json.Unmarshal(receipt.Result, &result); err != nil {
				errs <- err
				return
			}
			if !existing || receipt.Status != RequestComplete || result.Status != "cancelled" {
				errs <- fmt.Errorf("retry receipt = %+v, existing=%t", receipt, existing)
			}
		}()
	}
	group.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := store.BeginRequest("request-1", "task.cancel", []byte(`{"task_id":"other"}`)); !errors.Is(err, ErrRequestConflict) {
		t.Fatalf("changed retry error = %v, want request conflict", err)
	}
}
