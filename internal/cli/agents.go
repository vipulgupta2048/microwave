package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/vipulgupta2048/microwave/internal/agents"
	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/ui"
)

func (a *app) agentsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agents",
		Short: "List the coding agents on this Mac and whether " + brand.Name + " is connected",
		Long: "List the coding agents on this Mac and whether " + brand.Name + " is connected.\n\n" +
			"Use `agents add` to add the MCP server (and the skill, where the agent has a\n" +
			"skills folder) to each agent's own config, and `agents remove` to undo it.",
		Args: cobra.NoArgs,
		RunE: a.run(quickDeadline, func(context.Context, *cobra.Command, []string) error {
			return a.listAgents()
		}),
	}
	cmd.AddCommand(a.agentsAddCmd(), a.agentsRemoveCmd())
	return cmd
}

func (a *app) agentsAddCmd() *cobra.Command {
	var all, dry bool
	cmd := &cobra.Command{
		Use:   "add [agent...]",
		Short: "Connect " + brand.Name + " to coding agents (MCP server + skill)",
		Long: "Add the " + brand.Name + " MCP server and skill to coding agents.\n\n" +
			"With no agent names, every agent found on this Mac is connected (--all says so\n" +
			"explicitly). Agents: " + strings.Join(agents.IDs(), ", ") + ".\n\n" +
			"Existing entries in each config are kept, a .bak copy is made before the first\n" +
			"change, and a config that cannot be read is left untouched with an error.",
		Example: "  " + brand.Name + " agents add --dry-run\n  " + brand.Name + " agents add claude codex",
		RunE: a.run(quickDeadline, func(_ context.Context, _ *cobra.Command, args []string) error {
			return a.changeAgents(args, all, dry, false)
		}),
	}
	cmd.Flags().BoolVar(&all, "all", false, "every agent found on this Mac (the default with no names)")
	cmd.Flags().BoolVar(&dry, "dry-run", false, "print the exact change and write nothing")
	return cmd
}

func (a *app) agentsRemoveCmd() *cobra.Command {
	var all, dry bool
	cmd := &cobra.Command{
		Use:   "remove [agent...]",
		Short: "Disconnect " + brand.Name + " from coding agents",
		Args:  cobra.ArbitraryArgs,
		RunE: a.run(quickDeadline, func(_ context.Context, _ *cobra.Command, args []string) error {
			return a.changeAgents(args, all, dry, true)
		}),
	}
	cmd.Flags().BoolVar(&all, "all", false, "every agent found on this Mac (the default with no names)")
	cmd.Flags().BoolVar(&dry, "dry-run", false, "print the exact change and write nothing")
	return cmd
}

func (a *app) agentsEnvironment() (agents.Env, error) {
	if a.agentEnv != nil {
		return *a.agentEnv, nil
	}
	return agents.DefaultEnv()
}

// agentCommand is the binary agents will launch.
func (a *app) agentCommand() (string, error) {
	if a.agentEnv != nil {
		return "/test/bin/" + brand.Name, nil
	}
	return agents.Executable()
}

func (a *app) listAgents() error {
	env, err := a.agentsEnvironment()
	if err != nil {
		return err
	}
	command, err := a.agentCommand()
	if err != nil {
		return err
	}
	var list []agents.Status
	var rows [][]string
	for _, ag := range agents.All() {
		st := ag.Inspect(env, command)
		list = append(list, st)
		rows = append(rows, []string{
			st.Name, a.out.Dot(st.Detected) + " " + yesNo(st.Detected),
			mcpText(a.out, st), skillText(st),
		})
	}
	a.out.Emit("agents", map[string]any{"binary": command, "agents": list})
	if a.out.JSON {
		return nil
	}
	a.out.Table([]string{"AGENT", "FOUND", "MCP", "SKILL"}, rows)
	a.out.Line("")
	a.out.Line("  %s", a.out.Dim("next: "+brand.Name+" agents add --dry-run"))
	return nil
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func mcpText(out *ui.Out, st agents.Status) string {
	switch st.MCP {
	case agents.Connected:
		return out.OK("connected")
	case agents.Stale:
		return out.Warn("stale (other path)")
	case agents.Unreadable:
		return out.Fail("unreadable")
	}
	return out.Dim("-")
}

func skillText(st agents.Status) string {
	if st.Skill == "none" {
		return "AGENTS.md"
	}
	return st.Skill
}

// changeAgents runs add or remove over the chosen agents.
func (a *app) changeAgents(names []string, all, dry, remove bool) error {
	if all && len(names) > 0 {
		return usagef("pass agent names or --all, not both")
	}
	env, err := a.agentsEnvironment()
	if err != nil {
		return err
	}
	command, err := a.agentCommand()
	if err != nil {
		return err
	}
	targets, err := pickAgents(env, names)
	if err != nil {
		return err
	}
	opts := agents.Options{Command: command, DryRun: dry}
	if remove {
		opts.KeepSkills = sharedSkills(env, command, targets)
	}
	var results []agents.Result
	failed := 0
	for _, ag := range targets {
		var r agents.Result
		if remove {
			r = ag.Remove(env, opts)
		} else {
			r = ag.Add(env, opts)
		}
		if r.Error != "" {
			failed++
		}
		results = append(results, r)
	}
	a.out.EmitResult(commandNameOf(remove), failed == 0, map[string]any{"dryRun": dry, "binary": command, "agents": results})
	a.printChanges(env.Home, results, dry, remove)
	if failed > 0 {
		return &exitError{code: exitFailed, silent: true, err: fmt.Errorf("%d agent(s) failed", failed)}
	}
	return nil
}

// sharedSkills lists skill files that agents outside targets still use: a
// folder like ~/.agents/skills is read by several agents at once.
func sharedSkills(env agents.Env, command string, targets []agents.Agent) map[string]bool {
	chosen := map[string]bool{}
	for _, ag := range targets {
		chosen[ag.ID] = true
	}
	keep := map[string]bool{}
	for _, ag := range agents.All() {
		path := ag.SkillPath(env)
		if chosen[ag.ID] || path == "" {
			continue
		}
		if ag.Inspect(env, command).MCP == agents.Connected {
			keep[path] = true
		}
	}
	return keep
}

func commandNameOf(remove bool) string {
	if remove {
		return "agents remove"
	}
	return "agents add"
}

func pickAgents(env agents.Env, names []string) ([]agents.Agent, error) {
	if len(names) == 0 {
		var found []agents.Agent
		for _, ag := range agents.All() {
			if ag.Detected(env) {
				found = append(found, ag)
			}
		}
		if len(found) == 0 {
			return nil, ui.Explain("no coding agents found on this Mac", "none of the known agents is installed",
				"name one to set it up anyway: "+brand.Name+" agents add "+agents.IDs()[0])
		}
		return found, nil
	}
	var picked []agents.Agent
	seen := map[string]bool{}
	for _, name := range names {
		ag, ok := agents.Find(name)
		if !ok {
			return nil, usage(ui.Explain(fmt.Sprintf("unknown agent %q", name), "",
				"agents: "+strings.Join(agents.IDs(), ", ")))
		}
		if !seen[ag.ID] {
			seen[ag.ID] = true
			picked = append(picked, ag)
		}
	}
	return picked, nil
}

func (a *app) printChanges(home string, results []agents.Result, dry, remove bool) {
	if dry {
		a.out.Line("%s", a.out.Dim("dry run: nothing was written"))
	}
	for _, r := range results {
		mark := a.out.OK("✓")
		if r.Error != "" {
			mark = a.out.Fail("✗")
		}
		a.out.Line("%s %s", mark, r.Name)
		a.printChange(home, "mcp", r.MCP, dry)
		a.printChange(home, "skill", r.Skill, dry)
		if r.Error != "" {
			a.out.Line("    %s", r.Error)
		}
		if r.Hint != "" && !remove && r.Error == "" {
			a.out.Line("    %s %s", a.out.Dim("skill "), a.out.Dim(r.Hint))
		}
	}
}

func (a *app) printChange(home, label string, c *agents.Change, dry bool) {
	if c == nil {
		return
	}
	verb := c.Action
	if dry && (verb == agents.Added || verb == agents.Updated || verb == agents.Removed) {
		verb = "would be " + verb
	}
	a.out.Line("    %-5s  %-16s %s", label, verb, tilde(home, c.Path))
	if !dry {
		return
	}
	for _, l := range c.Diff {
		a.out.Line("      %s", l)
	}
}

func tilde(home, path string) string {
	if home != "" && strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + path[len(home):]
	}
	return path
}
