package delegation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	RequestAccepted = "accepted" // Receipt is durable; the operation may still need execution.
	RequestComplete = "complete" // Receipt contains the result acknowledged to the client.
)

// ErrRequestConflict marks a request ID reused with a different operation body.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrRequestConflict = errors.New("request ID conflicts with existing receipt")
)

// RequestReceipt records the durable outcome associated with one stable request ID.
type RequestReceipt struct {
	RequestID     string          `json:"request_id"`
	Operation     string          `json:"operation"`
	PayloadDigest string          `json:"payload_digest"`
	Status        string          `json:"status"`
	AcceptedAt    time.Time       `json:"accepted_at"`
	CompletedAt   time.Time       `json:"completed_at,omitempty"`
	Result        json.RawMessage `json:"result,omitempty"`
}

// WithRequestLock serializes retries of one request without blocking other IDs.
func (s *Store) WithRequestLock(id string, fn func() error) error {
	if !safeID.MatchString(id) {
		return fmt.Errorf("%w ID %q", ErrInvalidRequest, id)
	}
	digest := sha256.Sum256([]byte(id))
	return s.WithLock("request-"+hex.EncodeToString(digest[:16]), fn)
}

// BeginRequest durably reserves a request ID before its operation is applied.
// Reusing the ID with a different operation or payload is always refused.
func (s *Store) BeginRequest(id, operation string, payload []byte) (RequestReceipt, bool, error) {
	if !safeID.MatchString(id) || !validRequestOperation(operation) || !json.Valid(payload) {
		return RequestReceipt{}, false, fmt.Errorf("%w identity or JSON payload", ErrInvalidRequest)
	}
	digest := sha256.Sum256(payload)
	wantDigest := hex.EncodeToString(digest[:])
	var receipt RequestReceipt
	existing := false
	err := s.WithLock("requests", func() error {
		current, err := s.readRequestReceipt(id)
		if err == nil {
			if current.Operation != operation || current.PayloadDigest != wantDigest {
				return fmt.Errorf("%w: %q was already used with different content", ErrRequestConflict, id)
			}
			receipt, existing = current, true
			return nil
		}
		if !os.IsNotExist(err) {
			return err
		}
		receipt = RequestReceipt{RequestID: id, Operation: operation, PayloadDigest: wantDigest, Status: RequestAccepted, AcceptedAt: time.Now().UTC()}
		return s.writeRequestReceipt(receipt)
	})
	return receipt, existing, err
}

func (s *Store) CompleteRequest(id string, result []byte) (RequestReceipt, error) {
	if !safeID.MatchString(id) || !json.Valid(result) {
		return RequestReceipt{}, fmt.Errorf("%w ID or JSON result", ErrInvalidRequest)
	}
	var receipt RequestReceipt
	err := s.WithLock("requests", func() error {
		current, err := s.readRequestReceipt(id)
		if err != nil {
			return err
		}
		if current.Status == RequestComplete {
			if string(current.Result) != string(result) {
				return fmt.Errorf("request %q already completed with a different result", id)
			}
			receipt = current
			return nil
		}
		if current.Status != RequestAccepted {
			return fmt.Errorf("request %q has unsupported status %q", id, current.Status)
		}
		current.Status = RequestComplete
		current.CompletedAt = time.Now().UTC()
		current.Result = append(json.RawMessage(nil), result...)
		if err := s.writeRequestReceipt(current); err != nil {
			return err
		}
		receipt = current
		return nil
	})
	return receipt, err
}

// RequestReceipt returns the current persisted receipt for one request ID.
func (s *Store) RequestReceipt(id string) (RequestReceipt, error) {
	if !safeID.MatchString(id) {
		return RequestReceipt{}, fmt.Errorf("%w ID %q", ErrInvalidRequest, id)
	}
	return s.readRequestReceipt(id)
}

func (s *Store) readRequestReceipt(id string) (RequestReceipt, error) {
	data, err := os.ReadFile(filepath.Join(s.root, "requests", id+".json")) //#nosec G304 -- id is checked against safeID by callers
	if err != nil {
		return RequestReceipt{}, err
	}
	var receipt RequestReceipt
	if err := json.Unmarshal(data, &receipt); err != nil {
		return RequestReceipt{}, fmt.Errorf("decode request receipt %q: %w", id, err)
	}
	if receipt.RequestID != id || receipt.Operation == "" || receipt.PayloadDigest == "" ||
		(receipt.Status != RequestAccepted && receipt.Status != RequestComplete) ||
		(receipt.Status == RequestComplete && !json.Valid(receipt.Result)) {
		return RequestReceipt{}, fmt.Errorf("request receipt %q has unsupported or inconsistent state", id)
	}
	return receipt, nil
}

func (s *Store) writeRequestReceipt(receipt RequestReceipt) error {
	data, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(s.root, "requests", receipt.RequestID+".json"), append(data, '\n'))
}

func validRequestOperation(operation string) bool {
	if operation == "" || len(operation) > 80 || strings.TrimSpace(operation) != operation {
		return false
	}
	for _, r := range operation {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '.' && r != '_' && r != '-' {
			return false
		}
	}
	return true
}
