package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/nextlevelbuilder/goclaw/internal/departments"
	"github.com/nextlevelbuilder/goclaw/internal/gateway/methods"
	"github.com/nextlevelbuilder/goclaw/pkg/protocol"
)

// departmentsFile is the declarative file read by `goclaw departments apply -f`.
//
//	{
//	  "policy": {"reach": "chiefs", "blocked": [["Marketing", "Kế toán"]]},
//	  "departments": [
//	    {"name": "Công nghệ", "chiefs": ["cos-cn"], "managed": [], "members": ["dev", "qa"]}
//	  ]
//	}
//
// Every listed agent (key or UUID) joins the department; Chiefs also get the Chief flag
// and may manage extra departments. Agents not listed are untouched unless --replace.
type departmentsFile struct {
	Policy      *methods.DepartmentsPolicy `json:"policy,omitempty"`
	Departments []struct {
		Name    string   `json:"name"`
		Chiefs  []string `json:"chiefs"`
		Managed []string `json:"managed,omitempty"`
		Members []string `json:"members"`
	} `json:"departments"`
}

// departmentsFileToParams converts the friendly file into a departments.assign request.
func departmentsFileToParams(f departmentsFile, replace bool) (methods.DepartmentsAssignParams, error) {
	p := methods.DepartmentsAssignParams{Replace: replace, Policy: f.Policy}
	seen := map[string]string{}
	add := func(agent, dept string, chief bool, managed []string) error {
		agent = strings.TrimSpace(agent)
		if agent == "" {
			return fmt.Errorf("department %q: empty agent name", dept)
		}
		if prev, dup := seen[agent]; dup {
			return fmt.Errorf("agent %q listed in both %q and %q (an agent belongs to one department)", agent, prev, dept)
		}
		seen[agent] = dept
		p.Assignments = append(p.Assignments, methods.DepartmentAssignment{
			Agent: agent, Department: dept, IsChief: chief, ManagedDepartments: managed,
		})
		return nil
	}
	for _, d := range f.Departments {
		name := strings.TrimSpace(d.Name)
		if name == "" {
			return p, fmt.Errorf("a department has no name")
		}
		for _, c := range d.Chiefs {
			if err := add(c, name, true, d.Managed); err != nil {
				return p, err
			}
		}
		for _, m := range d.Members {
			if err := add(m, name, false, nil); err != nil {
				return p, err
			}
		}
	}
	if f.Policy != nil && f.Policy.Reach != "" && !departments.Reach(f.Policy.Reach).Valid() {
		return p, fmt.Errorf("policy.reach must be open, chiefs or closed")
	}
	return p, nil
}

// substituteDepartmentVars replaces ${NAME} placeholders and fails when one is left
// unresolved, so a half-filled template never reaches the gateway.
func substituteDepartmentVars(text string, vars []string) (string, error) {
	for _, kv := range vars {
		name, val, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			return "", fmt.Errorf("--var %q must be NAME=value", kv)
		}
		text = strings.ReplaceAll(text, "${"+name+"}", val)
	}
	if i := strings.Index(text, "${"); i >= 0 {
		end := strings.Index(text[i:], "}")
		if end < 0 {
			end = len(text) - i - 1
		}
		return "", fmt.Errorf("unresolved placeholder %s — pass --var NAME=value", text[i:i+end+1])
	}
	return text, nil
}

func departmentsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "departments",
		Short: "Manage departments + Chiefs that derive agent delegation reach",
		Long: "Give agents a department and an optional Chief flag; delegation permissions between\n" +
			"agents are then derived from one policy (open | chiefs | closed) instead of one\n" +
			"agent link per pair. Explicit agent links remain as exceptions.",
	}
	cmd.AddCommand(departmentsListCmd(), departmentsApplyCmd(), departmentsPolicyCmd())
	return cmd
}

func departmentsRPC(method string, params any) (json.RawMessage, error) {
	requireGateway()
	raw, _ := json.Marshal(params)
	resp, err := gatewayRPC(method, raw)
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, fmt.Errorf("%s", resp.Error.Message)
	}
	return json.Marshal(resp.Payload)
}

func departmentsListCmd() *cobra.Command {
	var jsonOut bool
	return &cobra.Command{
		Use:   "list",
		Short: "Show departments, Chiefs, the policy and derived edges",
		Run: func(cmd *cobra.Command, args []string) {
			payload, err := departmentsRPC(protocol.MethodDepartmentsMap, nil)
			deptExitOnErr(err)
			if jsonOut {
				fmt.Println(string(payload))
				return
			}
			var m methods.DepartmentsMapResult
			deptExitOnErr(json.Unmarshal(payload, &m))
			printDepartmentsMap(&m)
		},
	}
}

func printDepartmentsMap(m *methods.DepartmentsMapResult) {
	fmt.Printf("Policy: %s   Derived edges: %d\n\n", m.Policy.Reach, m.EdgeCount)
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "DEPARTMENT\tAGENT\tROLE")
	for _, d := range m.Departments {
		for _, a := range d.Members {
			role := "member"
			if a.IsChief {
				role = "Chief"
				if len(a.Managed) > 0 {
					role += " (also: " + strings.Join(a.Managed, ", ") + ")"
				}
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", d.Name, a.AgentKey, role)
		}
	}
	for _, a := range m.Unassigned {
		fmt.Fprintf(w, "—\t%s\tno department (explicit links only)\n", a.AgentKey)
	}
	w.Flush()
}

func departmentsApplyCmd() *cobra.Command {
	var (
		file    string
		replace bool
		dryRun  bool
		vars    []string
	)
	cmd := &cobra.Command{
		Use:   "apply -f departments.json",
		Short: "Apply a declarative department map (idempotent)",
		Run: func(cmd *cobra.Command, args []string) {
			if file == "" {
				fmt.Fprintln(os.Stderr, "Error: -f/--file is required")
				os.Exit(1)
			}
			data, err := os.ReadFile(file)
			deptExitOnErr(err)
			text, err := substituteDepartmentVars(string(data), vars)
			deptExitOnErr(err)
			var f departmentsFile
			deptExitOnErr(json.Unmarshal([]byte(text), &f))
			params, err := departmentsFileToParams(f, replace)
			deptExitOnErr(err)
			if dryRun {
				out, _ := json.MarshalIndent(params, "", "  ")
				fmt.Println(string(out))
				return
			}
			payload, err := departmentsRPC(protocol.MethodDepartmentsAssign, params)
			deptExitOnErr(err)
			var res methods.AssignResult
			deptExitOnErr(json.Unmarshal(payload, &res))
			fmt.Printf("Updated %d agent(s), cleared %d. Derived edges: %d (policy: %s)\n",
				res.Updated, res.Cleared, res.Map.EdgeCount, res.Map.Policy.Reach)
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "department map JSON file")
	cmd.Flags().BoolVar(&replace, "replace", false, "agents not in the file leave the department model")
	cmd.Flags().StringArrayVar(&vars, "var", nil, "replace ${NAME} in the file with a value (NAME=value, repeatable)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the request instead of sending it")
	return cmd
}

func departmentsPolicyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "policy <open|chiefs|closed>",
		Short: "Set how departments coordinate (open = all, chiefs = only through Chiefs, closed = none)",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			if !departments.Reach(args[0]).Valid() {
				fmt.Fprintln(os.Stderr, "Error: policy must be open, chiefs or closed")
				os.Exit(1)
			}
			_, err := departmentsRPC(protocol.MethodDepartmentsPolicySet, methods.DepartmentsPolicy{Reach: args[0]})
			deptExitOnErr(err)
			fmt.Println("Policy set to", args[0])
		},
	}
}

func deptExitOnErr(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
