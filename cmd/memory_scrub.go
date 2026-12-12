package cmd

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/nextlevelbuilder/goclaw/internal/memoryguard"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

func memoryCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "Maintain agent memory",
	}
	cmd.AddCommand(memoryScrubCmd())
	return cmd
}

func memoryScrubCmd() *cobra.Command {
	var tenant, agent string
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "scrub",
		Short: "Redact credentials already stored in agent memory",
		Long: `Scan a tenant's memory documents and episodic summaries and redact login credentials
(API keys, tokens, passwords, private keys, connection strings) that were stored before
credential redaction was enabled for memory writes.

Only credentials are touched. Phone numbers, emails, names, national IDs and bank
accounts are business data and are left as they are.

Run with --dry-run first: it reports counts and writes nothing. The command talks to the
database directly, so it does not need the gateway to be running.`,
		Example: `  goclaw memory scrub --tenant duongsinh --dry-run
  goclaw memory scrub --tenant duongsinh
  goclaw memory scrub --tenant <tenant-uuid> --agent <agent-uuid>`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(tenant) == "" {
				return fmt.Errorf("--tenant <slug|uuid> is required")
			}
			return runMemoryScrub(cmd, tenant, agent, dryRun)
		},
	}
	cmd.Flags().StringVar(&tenant, "tenant", "", "tenant slug or UUID (required)")
	cmd.Flags().StringVar(&agent, "agent", "", "limit to one agent UUID (default: every agent of the tenant)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "report what would change without writing anything")
	return cmd
}

func runMemoryScrub(cmd *cobra.Command, tenantArg, agentArg string, dryRun bool) error {
	ctx := cmd.Context()
	stores, closeStores, err := openMemoryScrubStores(ctx)
	if err != nil {
		return err
	}
	defer closeStores()

	tenantID, tenantSlug, err := resolveScrubTenant(ctx, stores.Tenants, tenantArg)
	if err != nil {
		return err
	}
	ctx = store.WithTenantID(ctx, tenantID)

	// Rewrites go through the guarded memory store so they behave like any other memory write
	// (revision journal in a later phase), but with the size budget disabled: scrub must only
	// touch credentials, never move unrelated entries into the archive.
	memoryguard.Wrap(stores, memoryguard.Options{MaxChars: func() int { return math.MaxInt }})
	deps := memoryguard.ScrubDeps{
		Memory: stores.Memory,
		// The scrub does its own redaction and needs the concrete UpdateText method.
		AgentIDs: func(ctx context.Context) ([]string, error) {
			agents, err := stores.Agents.List(ctx, "")
			if err != nil {
				return nil, err
			}
			ids := make([]string, 0, len(agents))
			for _, a := range agents {
				ids = append(ids, a.ID.String())
			}
			return ids, nil
		},
	}
	if stores.Episodic != nil {
		deps.Episodic = memoryguard.UnwrapEpisodic(stores.Episodic)
	}

	rep, err := memoryguard.Scrub(ctx, deps, memoryguard.ScrubOptions{AgentID: agentArg, DryRun: dryRun})
	if err != nil {
		return err
	}

	mode := "applied"
	if dryRun {
		mode = "dry-run (nothing written)"
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Tenant:            %s (%s)\n", tenantSlug, tenantID)
	fmt.Fprintf(out, "Mode:              %s\n", mode)
	fmt.Fprintf(out, "Memory documents:  %d scanned, %d with credentials\n", rep.DocsScanned, rep.DocsChanged)
	fmt.Fprintf(out, "Episodic summaries: %d scanned, %d with credentials\n", rep.EpisodicScanned, rep.EpisodicChanged)
	fmt.Fprintf(out, "Redactions:        %d (types: %s)\n", rep.Redactions, strings.Join(rep.Types, ", "))
	for _, e := range rep.Errors {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", e)
	}
	if len(rep.Errors) > 0 {
		return fmt.Errorf("scrub finished with %d warning(s)", len(rep.Errors))
	}
	return nil
}

func resolveScrubTenant(ctx context.Context, ts store.TenantStore, arg string) (uuid.UUID, string, error) {
	if id, err := uuid.Parse(arg); err == nil {
		t, err := ts.GetTenant(ctx, id)
		if err != nil || t == nil {
			return uuid.Nil, "", fmt.Errorf("tenant %s not found: %v", arg, err)
		}
		return t.ID, t.Slug, nil
	}
	t, err := ts.GetTenantBySlug(ctx, arg)
	if err != nil || t == nil {
		return uuid.Nil, "", fmt.Errorf("tenant %q not found: %v", arg, err)
	}
	return t.ID, t.Slug, nil
}
