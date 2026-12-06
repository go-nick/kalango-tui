package ui

// action is a button: what it's called, one line saying what it does, and the steps
// shown before anything happens. Live actions run from their page with enter; the
// others say they aren't available yet.
type action struct {
	key     string
	label   string
	explain string
	steps   []string
	undo    string
	live    bool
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
		key: "l", label: "DUP --dry-run",
		explain: "What would change: asks zypper what an update would do. Installs nothing",
		steps: []string{
			"Ask for the root password here in the terminal: zypper only answers as root, even for a dry run.",
			"Refresh the repositories and ask zypper what \"zypper dup\" would install, update and remove.",
			"Show the answer grouped by kalango, System and Your apps, with anything risky first: removals, a new kernel, kalango's own packages.",
		},
		undo: "Nothing changes, so there's nothing to undo.",
		live: true,
	}
	updateAll = action{
		key: "u", label: "DUP",
		explain: "Install the update: zypper dup, exactly what the dry run showed",
		steps: []string{
			"Use the DUP --dry-run you reviewed: zypper doesn't refresh the repositories in between, so it installs what the dry run showed. Locked packages stay as they are.",
			"Ask for the root password here.",
			"snapper takes a snapshot of the system before, and another after (openSUSE's zypper plugin does it).",
			"zypper downloads and installs everything, accepting package licenses as \"zypper dup\" asks you to. Big updates take a while.",
			"It keeps going even if this terminal closes, and keeps a log.",
			"Tell you how it went, and whether to restart.",
		},
		undo: "Boot the snapshot from before the update (the boot menu lists them), then make it permanent with \"snapper rollback\". kalango's History will do this for you later. Your files in /home are never touched.",
		live: true,
	}
	install = action{
		key: "i", label: "Install…",
		explain: "search the repositories and add a package",
		steps: []string{
			"Search openSUSE's repositories and kalango's.",
			"Pick a package, and press enter.",
			"Type the root password, if sudo asks. zypper adds what the package needs; snapper takes a snapshot before and after.",
			"It shows up under Your apps.",
		},
		undo: "Remove it again, or boot the snapshot from before it.",
		live: true,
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

var allActions = []action{checkRelease, checkHealth, preview, updateAll, install, remove, goBack}
