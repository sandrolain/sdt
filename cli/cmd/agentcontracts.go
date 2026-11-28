package cmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/agentcontract"
	"github.com/spf13/cobra"
)

var agentContractsCmd = &cobra.Command{Use: "contracts", Short: "Portable SDT agent responsibility contracts"}

var agentContractsCapabilitiesCmd = &cobra.Command{
	Use: "capabilities <adapter>", Short: "Show capability evidence for a protocol adapter", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if args[0] != "acp" {
			return fmt.Errorf("unknown adapter %q (known: acp)", args[0])
		}
		items := agentcontract.ACPBaseline()
		switch getFormat(cmd) {
		case fmtJSON:
			out, err := json.MarshalIndent(items, "", "  ")
			if err != nil {
				return err
			}
			outputBytes(cmd, out)
		case fmtYAML:
			out, err := yaml.Marshal(items)
			if err != nil {
				return err
			}
			outputBytes(cmd, out)
		default:
			for _, item := range items {
				line := fmt.Sprintf("%-48s %s", item.Capability, item.Status)
				if item.Evidence != "" {
					line += " — " + item.Evidence
				}
				outputString(cmd, line+"\n")
			}
		}
		return nil
	},
}

var agentContractsListCmd = &cobra.Command{
	Use: useList, Short: "List the portable agent contracts", Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, _ []string) {
		contracts := agentcontract.List()
		switch getFormat(cmd) {
		case fmtJSON:
			out, err := json.MarshalIndent(contracts, "", "  ")
			exitWithError(cmd, err)
			outputBytes(cmd, out)
		case fmtYAML:
			out, err := yaml.Marshal(contracts)
			exitWithError(cmd, err)
			outputBytes(cmd, out)
		default:
			for _, c := range contracts {
				outputString(cmd, fmt.Sprintf("%-27s %-10s %s\n", c.ID, c.Domain, c.Title))
			}
		}
	},
}

var agentContractsShowCmd = &cobra.Command{
	Use: "show <id>", Short: "Show one portable agent contract", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		contract, err := agentcontract.Lookup(args[0])
		if err != nil {
			return err
		}
		switch getFormat(cmd) {
		case fmtJSON:
			out, err := json.MarshalIndent(contract, "", "  ")
			if err != nil {
				return err
			}
			outputBytes(cmd, out)
		case fmtYAML:
			out, err := yaml.Marshal(contract)
			if err != nil {
				return err
			}
			outputBytes(cmd, out)
		default:
			var b strings.Builder
			fmt.Fprintf(&b, "%s — %s\n%s\n\nResponsibilities:\n", contract.ID, contract.Title, contract.Mission)
			writeBullets(&b, contract.Responsibilities)
			fmt.Fprintf(&b, "\nInputs:\n")
			writeBullets(&b, contract.Inputs)
			fmt.Fprintf(&b, "\nOutputs:\n")
			writeBullets(&b, contract.Outputs)
			fmt.Fprintf(&b, "\nAllowed mutations:\n")
			writeBullets(&b, contract.Allowed)
			fmt.Fprintf(&b, "\nExcluded actions:\n")
			writeBullets(&b, contract.Excluded)
			fmt.Fprintf(&b, "\nExisting roles: %s\nProfiles: %s\nEvidence:\n", strings.Join(contract.Roles, ", "), strings.Join(contract.Profiles, ", "))
			writeBullets(&b, contract.Evidence)
			outputString(cmd, b.String())
		}
		return nil
	},
}

func writeBullets(b *strings.Builder, items []string) {
	for _, item := range items {
		fmt.Fprintf(b, "- %s\n", item)
	}
	if len(items) == 0 {
		b.WriteString("- none\n")
	}
}

func init() {
	agentContractsCmd.AddCommand(agentContractsListCmd, agentContractsShowCmd, agentContractsCapabilitiesCmd)
	agentCmd.AddCommand(agentContractsCmd)
}
