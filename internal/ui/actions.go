package ui

// action is a button: what it's called, one line saying what it does, and the steps
// shown before anything happens. Live actions run; the others open their plan and
// say they aren't available yet.
type action struct {
	key     string
	label   string
	explain string
	steps   []string
	undo    string
}

var (
	checkRelease = action{
		key: "c", label: "Check for a new release",
		explain: "asks whether a newer tested kalango exists; installs nothing",
		steps: []string{
			"Read the list of published kalango releases.",
			"Compare it with the release on this machine.",
			"Tell you what's new. Nothing is installed.",
		},
		undo: "Nothing changes, so there's nothing to undo.",
	}
	checkHealth = action{
		key: "h", label: "Check health",
		explain: "checks that kalango's apps are running as they should",
		steps: []string{
			"Check the top bar, launcher and notifications are running.",
			"Check your shortcuts are active.",
			"Check the window borders and tiling are loaded.",
			"Tell you what's wrong, in plain words, and how to fix it.",
		},
		undo: "Nothing changes, so there's nothing to undo.",
	}
	preview = action{
		key: "l", label: "What would change",
		explain: "a dry run of the update; installs nothing",
		steps: []string{
			"Ask zypper what an update would install, update or remove.",
			"Group it by kalango, system and your apps.",
			"Point out anything risky: removals, a new kernel, anything kalango needs.",
		},
		undo: "Nothing changes, so there's nothing to undo.",
	}
	update = action{
		key: "u", label: "Update…",
		explain: "snapshot first, then zypper; you can undo it from History",
		steps: []string{
			"Show you what will change, and wait for your OK.",
			"Take a snapshot of the system, labelled \"kalango: before update\".",
			"Open zypper here in the terminal. It asks for your password, and sometimes a question: answer as you normally would.",
			"Take a second snapshot when it's done.",
			"Check kalango's apps still work.",
			"Tell you what changed, and whether to restart.",
		},
		undo: "History › Go back to before it. Your files in /home are never touched.",
	}
	install = action{
		key: "i", label: "Install…",
		explain: "find a package and add it; snapshot first",
		steps: []string{
			"Search the repositories for what you want.",
			"Take a snapshot of the system.",
			"Open zypper here to install it; it asks for your password.",
			"Refresh the list, so it shows under Your apps.",
		},
		undo: "Remove it again, or History › Go back to before it.",
	}
	remove = action{
		key: "x", label: "Remove…",
		explain: "take out something you installed; snapshot first",
		steps: []string{
			"Pick one of your apps.",
			"Warn you if kalango or the system needs it.",
			"Take a snapshot of the system.",
			"Open zypper here to remove it; it asks for your password.",
		},
		undo: "Install it again, or History › Go back to before it.",
	}
	goBack = action{
		key: "b", label: "Go back to before an update…",
		explain: "returns the system to a snapshot; your files stay",
		steps: []string{
			"Pick an update from History.",
			"See what going back restores: the installed packages.",
			"And what it doesn't: your files in /home, and Flatpak apps.",
			"Switch to the snapshot from before the update.",
			"Restart the computer to finish.",
		},
		undo: "Go back again to the snapshot taken after the update.",
	}
)

var allActions = []action{checkRelease, checkHealth, preview, update, install, remove, goBack}
