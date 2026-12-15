package toolbox

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"
)

// DNSResult holds the results of a DNS lookup.
type DNSResult struct {
	Host    string   `json:"host"    yaml:"host"`
	Type    string   `json:"type"    yaml:"type"`
	Records []string `json:"records" yaml:"records"`
}

// dnsLookup performs the DNS lookup of the given type for the host.
func dnsLookup(host, recordType string) ([]string, error) {
	switch strings.ToUpper(recordType) {
	case "A", "AAAA":
		return dnsLookupIPs(host, recordType, net.LookupIP)
	case "MX":
		records, err := net.LookupMX(host)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(records))
		for _, mx := range records {
			out = append(out, fmt.Sprintf("%d %s", mx.Pref, mx.Host))
		}
		return out, nil
	case "TXT":
		records, err := net.LookupTXT(host)
		if err != nil {
			return nil, err
		}
		return records, nil
	case "CNAME":
		cname, err := net.LookupCNAME(host)
		if err != nil {
			return nil, err
		}
		return []string{cname}, nil
	case "NS":
		records, err := net.LookupNS(host)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(records))
		for _, ns := range records {
			out = append(out, ns.Host)
		}
		return out, nil
	case "PTR":
		names, err := net.LookupAddr(host)
		if err != nil {
			return nil, err
		}
		return names, nil
	default:
		return nil, fmt.Errorf("unsupported DNS record type %q; supported: A, AAAA, MX, TXT, CNAME, NS, PTR", recordType)
	}
}

func dnsLookupIPs(host, recordType string, lookup func(string) ([]net.IP, error)) ([]string, error) {
	ips, err := lookup(host)
	if err != nil {
		return nil, err
	}

	recordType = strings.ToUpper(recordType)
	records := make([]string, 0, len(ips))
	for _, ip := range ips {
		if recordType == "A" && ip.To4() != nil {
			records = append(records, ip.To4().String())
		}
		if recordType == "AAAA" && ip.To4() == nil && ip.To16() != nil {
			records = append(records, ip.String())
		}
	}
	return records, nil
}

var dnsCmd = &cobra.Command{
	Use:   "dns",
	Short: "DNS lookup for a host",
	Long: `Perform a DNS lookup for the given host and record type.

Supported record types: A (default), AAAA, MX, TXT, CNAME, NS, PTR

A returns only IPv4 addresses; AAAA returns only IPv6 addresses. Address order
follows the system resolver.

PTR performs a reverse DNS lookup (pass an IP address as --host).

Examples:
  sdtx dns --host example.com
  sdtx dns --host example.com --type MX
  sdtx dns --host example.com --type TXT --format json
  sdtx dns --host 8.8.8.8 --type PTR`,
	Run: func(cmd *cobra.Command, args []string) {
		requireFlag(cmd, "host")
		host := getStringFlag(cmd, "host", false)
		recordType := getStringFlag(cmd, "type", false)
		if recordType == "" {
			recordType = "A"
		}
		format := getFormat(cmd)

		records, err := dnsLookup(host, recordType)
		exitWithError(cmd, err)

		result := DNSResult{
			Host:    host,
			Type:    strings.ToUpper(recordType),
			Records: records,
		}

		switch format {
		case fmtJSON:
			out, merr := json.MarshalIndent(result, "", "  ")
			exitWithError(cmd, merr)
			outputBytes(cmd, out)
		case fmtYAML:
			out, merr := yaml.Marshal(result)
			exitWithError(cmd, merr)
			outputBytes(cmd, out)
		default:
			for _, r := range records {
				outputString(cmd, r)
			}
		}
	},
}

func init() {
	dnsCmd.Flags().String("host", "", "Hostname or IP address to look up (required)")
	dnsCmd.Flags().String("type", "A", "DNS record type: A|AAAA|MX|TXT|CNAME|NS|PTR")
	rootCmd.AddCommand(dnsCmd)
}
