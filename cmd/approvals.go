package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/pkg/protocol"
)

func approvalsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "approvals",
		Short: "Manage pending tool approval requests (list, approve, deny)",
	}
	cmd.AddCommand(approvalsListCmd())
	cmd.AddCommand(approvalsApproveCmd())
	cmd.AddCommand(approvalsDenyCmd())
	return cmd
}

func approvalsListCmd() *cobra.Command {
	var status, agentID string
	var limit int
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List tool approval requests",
		Run: func(cmd *cobra.Command, args []string) {
			st := status
			if st == "all" {
				st = ""
			}
			params, _ := json.Marshal(map[string]any{
				"status":  st,
				"agentId": agentID,
				"limit":   limit,
			})
			resp, err := gatewayRPC(protocol.MethodToolApprovalList, json.RawMessage(params))
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			if !resp.OK {
				fmt.Fprintf(os.Stderr, "Failed: %s\n", resp.Error.Message)
				os.Exit(1)
			}
			raw, _ := json.Marshal(resp.Payload)
			var out struct {
				Requests []store.ApprovalRequest `json:"requests"`
			}
			if err := json.Unmarshal(raw, &out); err != nil {
				fmt.Fprintf(os.Stderr, "Error parsing response: %v\n", err)
				os.Exit(1)
			}
			if jsonOut {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				_ = enc.Encode(out.Requests)
				return
			}
			if len(out.Requests) == 0 {
				fmt.Println("No approval requests.")
				return
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tSTATUS\tTOOL\tCLASS\tREQUESTED_BY\tEXPIRES")
			for _, r := range out.Requests {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
					r.ID, r.Status, r.ToolName, r.EffectClass, r.RequestedBy, r.ExpiresAt.Format("2006-01-02 15:04"))
			}
			_ = tw.Flush()
		},
	}
	cmd.Flags().StringVar(&status, "status", "pending", "filter by status (pending|approved|denied|expired|all)")
	cmd.Flags().StringVar(&agentID, "agent", "", "filter by agent UUID")
	cmd.Flags().IntVar(&limit, "limit", 50, "max rows to return")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output JSON")
	return cmd
}

func approvalsApproveCmd() *cobra.Command {
	return approvalsDecideCmd("approve", "Approve a pending tool approval request", protocol.MethodToolApprovalApprove)
}

func approvalsDenyCmd() *cobra.Command {
	return approvalsDecideCmd("deny", "Deny a pending tool approval request", protocol.MethodToolApprovalDeny)
}

func approvalsDecideCmd(use, short, method string) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   use + " <id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			params, _ := json.Marshal(map[string]any{"id": args[0]})
			resp, err := gatewayRPC(method, json.RawMessage(params))
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			if !resp.OK {
				fmt.Fprintf(os.Stderr, "Failed: %s\n", resp.Error.Message)
				os.Exit(1)
			}
			if jsonOut {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				_ = enc.Encode(resp.Payload)
				return
			}
			raw, _ := json.Marshal(resp.Payload)
			var out struct {
				Request store.ApprovalRequest `json:"request"`
			}
			if err := json.Unmarshal(raw, &out); err == nil && out.Request.ID != [16]byte{} {
				fmt.Printf("%s: %s (%s)\n", out.Request.Status, out.Request.ID, out.Request.ToolName)
				return
			}
			fmt.Println("OK")
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output JSON")
	return cmd
}
