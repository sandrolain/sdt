//go:build unix

package agentcli

import (
	"encoding/json"
	"fmt"

	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/segmentio/ksuid"
	"github.com/spf13/cobra"
)

func runTaskBrokerReload(cmd *cobra.Command, _ []string) error {
	store, root, err := taskStore(false)
	if err != nil {
		return err
	}
	if _, err := EnsureTaskBroker(root, store); err != nil {
		return err
	}
	request := struct {
		RequestID string `json:"request_id"`
	}{RequestID: ksuid.New().String()}
	var receipt delegation.RequestReceipt
	if err := agentipc.PostJSON(cmd.Context(), root, "/v1/config/reload", request, &receipt); err != nil {
		return err
	}
	var result struct {
		Revision uint64 `json:"revision"`
		Digest   string `json:"digest"`
	}
	if err := json.Unmarshal(receipt.Result, &result); err != nil {
		return fmt.Errorf("decode configuration reload receipt: %w", err)
	}
	if getFormat(cmd) == formatText {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "ACP configuration active at revision %d (%s)\n", result.Revision, result.Digest)
		return err
	}
	return outputValue(cmd, result)
}
