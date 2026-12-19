// Every sentence of the Windows setup, as plain data: the public Windows guide
// quotes it, and its tests import this file. Text between backticks is a
// command. Anchors are the guide's section ids.
export const windowsSetupCopy = {
  guide: {
    url: 'https://app.lykeion.tech/docs/windows-setup/',
    label: 'Read the Windows setup guide',
  },
  heading: 'Set up this computer',
  checking: 'Checking this PC',
  tryAgain: 'Try again',
  states: {
    'no-wsl': {
      text: 'Lykeion runs agents in WSL, the Linux environment built into Windows. Turn it on once: open PowerShell as administrator, run `wsl --install --no-distribution`, then restart your PC.',
      button: 'Check again',
      anchor: 'turn-on-wsl',
    },
    'wsl1-only': {
      text: 'Your PC has an older WSL. Run `wsl --update` in PowerShell, then come back.',
      button: 'Check again',
      anchor: 'update-wsl',
    },
    'no-virtualization': {
      text: 'WSL needs virtualization, which is off on this PC. Turn on Virtual Machine Platform, or ask your IT team to enable virtualization.',
      button: 'Check again',
      anchor: 'virtualization',
    },
    'no-distro': {
      text: "Set up Lykeion's Linux environment. This downloads about 390 MB and takes a few minutes.",
      button: 'Set up',
      anchor: 'set-up',
    },
    'stale-distro': {
      text: "Lykeion's Linux environment needs an update.",
      button: 'Update',
      anchor: 'set-up',
    },
    // The daemon reported wsl_interop or wsl_automount.
    unprotected: {
      text: "Lykeion's Linux environment was changed so agents could reach Windows. Set it up again to restore the protection.",
      button: 'Set up again',
      anchor: 'protection',
    },
    'no-answer': {
      text: "Windows didn't answer in time.",
      button: 'Try again',
      anchor: 'set-up',
    },
  },
  steps: {
    download: 'Downloading Linux',
    verify: 'Checking the download',
    import: 'Installing',
    packages: 'Installing tools',
    harden: 'Securing',
    restart: 'Restarting',
    done: 'Done',
  },
  // The desktop app words these (apps/desktop/src/wsl-setup.ts and wsl.ts) and
  // the screen shows what it receives; a test keeps the two the same.
  errors: {
    download: 'Lykeion could not download Linux. Check your connection and try again.',
    verify: 'Lykeion could not verify the Linux download. Check your connection and try again.',
    import: 'Lykeion could not install Linux on this PC.',
    packages: 'Lykeion could not install its tools. Check your connection and try again.',
    restart: 'Lykeion could not restart Linux.',
    unfinished: 'Lykeion could not finish setting up Linux.',
    running: 'Setup is already running.',
  },
  terminal: {
    title: 'Run these in the Lykeion terminal',
    open: 'Open Lykeion terminal',
  },
} as const;
