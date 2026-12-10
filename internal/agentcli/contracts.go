//go:build unix

package agentcli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/agentcontract"
	"github.com/spf13/cobra"
)

func NewContractsCommand() *cobra.Command {
	contracts := &cobra.Command{Use: "contracts", Short: "Portable agent responsibility contracts"}
	contracts.AddCommand(newContractsListCommand(), newContractsShowCommand(), newContractsCapabilitiesCommand())
	return contracts
}

func newContractsListCommand() *cobra.Command {
	return &cobra.Command{Use: taskListCommandName, Short: "List the portable agent contracts", Args: cobra.NoArgs, RunE: runContractsList}
}

func runContractsList(cmd *cobra.Command, _ []string) error {
	items := agentcontract.List()
	if format := flagString(cmd, "format", formatText); format == formatText {
		for _, item := range items {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%-27s %-10s %s\n", item.ID, item.Domain, item.Title); err != nil {
				return err
			}
		}
		return nil
	}
	return outputContracts(cmd, items)
}

func newContractsShowCommand() *cobra.Command {
	return &cobra.Command{Use: "show <id>", Short: "Show one portable agent contract", Args: cobra.ExactArgs(1), RunE: runContractsShow}
}

func runContractsShow(cmd *cobra.Command, args []string) error {
	item, err := agentcontract.Lookup(args[0])
	if err != nil {
		return err
	}
	if format := flagString(cmd, "format", formatText); format == formatText {
		return writeContractText(cmd, item)
	}
	return outputContracts(cmd, item)
}

func newContractsCapabilitiesCommand() *cobra.Command {
	return &cobra.Command{Use: "capabilities <adapter>", Short: "Show capability evidence for a protocol adapter", Args: cobra.ExactArgs(1), RunE: runContractsCapabilities}
}

func runContractsCapabilities(cmd *cobra.Command, args []string) error {
	if args[0] != "acp" {
		return fmt.Errorf("unknown adapter %q (known: acp)", args[0])
	}
	items := agentcontract.ACPBaseline()
	if format := flagString(cmd, "format", formatText); format == formatText {
		for _, item := range items {
			line := fmt.Sprintf("%-48s %s", item.Capability, item.Status)
			if item.Evidence != "" {
				line += " — " + item.Evidence
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), line); err != nil {
				return err
			}
		}
		return nil
	}
	return outputContracts(cmd, items)
}

func outputContracts(cmd *cobra.Command, value any) error {
	var data []byte
	var err error
	switch flagString(cmd, "format", formatText) {
	case formatJSON:
		data, err = json.MarshalIndent(value, "", "  ")
	case formatYAML:
		data, err = yaml.Marshal(value)
	default:
		return fmt.Errorf("unsupported output format")
	}
	if err != nil {
		return err
	}
	if flagString(cmd, "format", formatText) == formatJSON {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}
	_, err = cmd.OutOrStdout().Write(data)
	return err
}

func writeContractText(cmd *cobra.Command, item agentcontract.Contract) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s — %s\n%s\n\nResponsibilities:\n", item.ID, item.Title, item.Mission)
	writeBullets(&b, item.Responsibilities)
	fmt.Fprintln(&b, "\nInputs:")
	writeBullets(&b, item.Inputs)
	fmt.Fprintln(&b, "\nOutputs:")
	writeBullets(&b, item.Outputs)
	fmt.Fprintln(&b, "\nAllowed mutations:")
	writeBullets(&b, item.Allowed)
	fmt.Fprintln(&b, "\nExcluded actions:")
	writeBullets(&b, item.Excluded)
	fmt.Fprintf(&b, "\nExisting roles: %s\nProfiles: %s\nEvidence:\n", strings.Join(item.Roles, ", "), strings.Join(item.Profiles, ", "))
	writeBullets(&b, item.Evidence)
	_, err := cmd.OutOrStdout().Write([]byte(b.String()))
	return err
}

func writeBullets(b *strings.Builder, items []string) {
	for _, item := range items {
		fmt.Fprintf(b, "- %s\n", item)
	}
	if len(items) == 0 {
		b.WriteString("- none\n")
	}
}
