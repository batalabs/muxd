// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package domain

import "slices"

// CommandDef describes a slash command available to the user.
type CommandDef struct {
	Name        string
	Aliases     []string // other names that run the same command
	Usage       string   // arguments after the name, e.g. "<title>"
	Description string   // one line, shown in the /help overview
	Details     string   // shown by /help <command>; may span lines
	Group       string   // display group for /help
	TUIOnly     bool
}

// CommandDefs is the single source of truth for all slash commands.
var CommandDefs = []CommandDef{
	// Sessions
	{Name: "/new", Description: "start a new session", Group: "session",
		Details: "Starts a fresh conversation on the current worker. The previous session is kept; find it again with /sessions or Ctrl+R."},
	{Name: "/sessions", Description: "find and open a past session (Ctrl+R)", Group: "session",
		Details: "Opens the session picker. Type to filter, Enter to open."},
	{Name: "/resume", Aliases: []string{"/continue"}, Usage: "[<session-id>]", Description: "resume a session by ID", Group: "session",
		Details: "Resumes a session by ID; a unique ID prefix is enough. Without an ID it opens the session picker."},
	{Name: "/branch", Usage: "[--at <n>]", Description: "fork this conversation into a new session", Group: "session",
		Details: "Copies the conversation into a new session so you can try a different direction. --at <n> forks at message n instead of the latest."},
	{Name: "/rename", Usage: "<title>", Description: "rename this session", Group: "session"},
	{Name: "/clear", Description: "clear the screen (the session is kept)", Group: "session", TUIOnly: true},
	{Name: "/refresh", Description: "reload this session's messages", Group: "session", TUIOnly: true},

	// Working
	{Name: "/undo", Description: "undo the last agent turn's file changes", Group: "working", TUIOnly: true,
		Details: "Restores the project files to how they were before the agent's last turn. Needs a git repository."},
	{Name: "/redo", Description: "redo the last undone turn", Group: "working", TUIOnly: true},
	{Name: "/attach", Usage: "[<path> | pick]", Description: "attach a file to your next message", Group: "working", TUIOnly: true,
		Details: "Queues a local file for the next message. Without a path, or with pick, it opens a file picker. You can also type @path in a message; Tab completes paths."},
	{Name: "/mode", Usage: "[code|ask|architect]", Description: "change how the agent works", Group: "working", TUIOnly: true,
		Details: "code: reads and edits files (default).\nask: answers questions without changing files.\narchitect: plans changes without making them."},
	{Name: "/permissions", Usage: "[ask|accept-edits|full-auto]", Description: "choose which actions need your approval", Group: "working", TUIOnly: true,
		Details: "ask: approve shell commands and file edits (default).\naccept-edits: file edits inside the project run without asking; shell commands still ask.\nfull-auto: nothing asks, except access to secrets such as .env files, credentials and SSH keys.\n/permissions <mode> changes the saved default for every session. The approval dialog's \"don't ask again for edits in this session\" affects only the current session."},
	{Name: "/thinking", Usage: "[on|off|toggle|budget <n>]", Description: "control extended thinking", Group: "working", TUIOnly: true,
		Details: "Turns the model's extended reasoning on or off. budget <n> sets how many tokens it may spend thinking."},
	{Name: "/consult", Usage: "[<question>]", Description: "ask another model for a second opinion", Group: "working",
		Details: "Sends a question to the consult model (set with /config set model.consult). Without a question it asks about the last exchange."},
	{Name: "/remember", Usage: "[<key> <value> | --remove <key>]", Description: "save or list facts about this project", Group: "working",
		Details: "Saves a fact the agent sees in every session for this project, such as /remember test_command \"go test ./...\". Without arguments it lists saved facts; --remove <key> deletes one."},
	{Name: "/sh", Description: "run shell commands directly", Group: "working", TUIOnly: true,
		Details: "Switches the prompt to a shell in the project folder. Type exit to return to the agent."},

	// Workers
	{Name: "/workers", Aliases: []string{"/nodes"}, Description: "choose the worker that runs your sessions (F3)", Group: "workers", TUIOnly: true,
		Details: "On a shared Hub, lists the workers you can use and their projects. Choosing one starts a new session there."},
	{Name: "/model", Description: "choose another model on this worker", Group: "workers", TUIOnly: true,
		Details: "On a shared Hub, lists the models available on the current worker. Choosing one starts a new session. On the built-in Hub, lists the models saved under Models in the dashboard. Choosing one makes it the default, and open sessions switch to it."},
	{Name: "/remote-files", Description: "browse the worker's files and copy them here", Group: "workers", TUIOnly: true},
	{Name: "/transfer", Usage: "<remote|local>", Description: "copy files between this computer and the worker", Group: "workers", TUIOnly: true,
		Details: "remote: browse the worker's files and copy one here.\nlocal: pick a file on this computer and upload it to the worker."},

	// Setup
	{Name: "/config", Usage: "[show [<section>] | set <key> <value> | unset <key> | reset]", Description: "show or change settings", Group: "config",
		Details: "show lists every setting; show <section> narrows it (models, tools, theme).\nset <key> <value> changes one, e.g. /config set footer.cost false. Tab completes keys.\nAPI keys are saved in the operating system credential store, never in config.json; unset <key> removes one.\nreset restores the defaults and keeps saved keys."},
	{Name: "/tools", Usage: "[list | enable|disable|toggle <name> | profile <safe|coder|research>]", Description: "choose which tools the agent can use", Group: "config",
		Details: "Without arguments it opens a picker. Profiles: safe turns off shell commands, web access and messaging; coder turns everything on; research can read and search the web but not edit files or run commands."},
	{Name: "/schedule", Usage: "[list | add-task <time> <prompt> | add <tool> <time> <json> | cancel <id>]", Description: "run prompts or tools later", Group: "config",
		Details: "<time> is HH:MM today or an RFC 3339 time. Add --daily or --hourly to repeat.\nExample: /schedule add-task 09:00 \"summarize yesterday's commits\" --daily"},
	{Name: "/skills", Description: "list the skills in this project", Group: "config", TUIOnly: true},
	{Name: "/skill", Usage: "<name> [<input>]", Description: "preview a skill", Group: "config", TUIOnly: true},
	{Name: "/prompt", Usage: "[<name> [<input>]]", Description: "list or preview saved prompts", Group: "config", TUIOnly: true},
	{Name: "/lsp", Description: "show code-intelligence servers and languages", Group: "config", TUIOnly: true},
	{Name: "/qr", Usage: "[new]", Description: "show a QR code for the muxd mobile app", Group: "config", TUIOnly: true,
		Details: "Shows a code the muxd mobile app scans to connect to this worker. new issues a fresh code."},

	// Appearance
	{Name: "/spinner", Description: "pick the working animation", Group: "look", TUIOnly: true},
	{Name: "/dashboard", Description: "open the Hub dashboard in your browser (F4)", Group: "look", TUIOnly: true},
	{Name: "/emoji", Description: "pick the status-line emoji (devil, muxd mark, none, …)", Group: "look", TUIOnly: true},

	// General
	{Name: "/help", Usage: "[<command> | keys]", Description: "show help; /help <command> for details", Group: "general"},
	{Name: "/quit", Aliases: []string{"/exit"}, Description: "quit muxd (Ctrl+D)", Group: "general", TUIOnly: true},
}

// CommandHelp returns the list of commands visible in the TUI.
func CommandHelp() []CommandDef {
	return append([]CommandDef(nil), CommandDefs...)
}

// FindCommand returns the command with this name or alias. The leading slash is optional.
func FindCommand(name string) (CommandDef, bool) {
	if name == "" {
		return CommandDef{}, false
	}
	if name[0] != '/' {
		name = "/" + name
	}
	for _, c := range CommandDefs {
		if c.Name == name {
			return c, true
		}
		if slices.Contains(c.Aliases, name) {
			return c, true
		}
	}
	return CommandDef{}, false
}

// CommandGroups defines the display order and labels for help groups.
var CommandGroups = []struct {
	Key   string
	Label string
}{
	{"session", "Sessions"},
	{"working", "Working"},
	{"workers", "Workers (shared Hub)"},
	{"config", "Setup"},
	{"look", "Look"},
	{"general", "General"},
}
