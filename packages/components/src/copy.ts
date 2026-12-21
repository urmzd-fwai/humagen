/**
 * All user-facing strings in one table so hosts can rebrand or translate
 * without forking. Conventions follow Slack's UI: buttons in Title Case,
 * everything else in sentence case, no end punctuation in headings, one
 * neutral voice, no emoji in buttons or headings.
 */
const OUTCOMES: Record<string, string> = {
  allowed_once: "Allowed once",
  raised: "Limit raised",
  kept: "Kept",
  discarded: "Discarded",
  replied: "Answered",
  done: "Done",
  retried: "Retried",
  handled: "Handled",
};

export const defaultCopy = {
  bigQueryConnection: {
    title: "BigQuery",
    close: "Close",
    intro:
      "Connect your Google account, choose the datasets and query limits, then verify metadata access. Metadata stays private until you publish it.",
    configure: "Add a BigQuery connection",
    name: "Connection name",
    cloudProject: "Google Cloud project",
    datasets: "Datasets",
    datasetsHint:
      "List 1–50 dataset IDs, separated by commas or new lines. Only these datasets will be crawled.",
    location: "Location (optional)",
    authentication: "Authentication",
    authenticationHint:
      "Google authorization is separate from Drive. Do not paste a service-account key or access token.",
    googleAccount: "Your Google account",
    connectGoogle: "Connect Google Account",
    reconnectGoogle: "Reconnect Google Account",
    connectFirst: "Connect your Google account before saving this connection.",
    accountReady: "Google account authorized. Dataset access is checked after you save.",
    oauthUnavailable:
      "Google authorization is unavailable. An administrator can enable this connection for the workspace.",
    useGoogleAccount: "Use Reconnected Account",
    reconnected:
      "This connection now uses your renewed Google authorization. Verify metadata access again.",
    reconnectFailed:
      "This connection could not use your Google account. Reconnect Google, reload this list, then try again.",
    allDatasets: "all datasets",
    adcScopes: (scopes: string) => `Deployment access is limited to ${scopes}.`,
    defaultCredentials: "Application Default Credentials",
    reference: "Existing credential reference",
    credentialRef: "Credential reference",
    referenceHint: (starts: string) =>
      `Use an existing reference under: ${starts}. Never enter its value.`,
    maxGiB: "Maximum query bytes (GiB)",
    maxRows: "Maximum result rows",
    timeout: "Query timeout (seconds)",
    refresh: "Metadata refresh (hours)",
    limitsHint:
      "Google account connections list metadata only. Approved deployment credentials can also run bounded read-only queries. Metadata verification never runs a query.",
    save: "Save Connection",
    saving: "Saving Connection…",
    saved: "Connection saved privately. Verify metadata access before publishing.",
    saveFailed:
      "The connection could not be saved. Reload connections to check whether it exists, then check the name, datasets and authorization. Your input is unchanged.",
    configured: "Configured connections",
    reload: "Reload Connections",
    loading: "Loading configured connections…",
    loadFailed: "Configured connections could not be loaded. Reload connections to try again.",
    empty:
      "No BigQuery connection is visible yet. Connect your Google account and add the datasets you want to use.",
    select: "Configured BigQuery connection",
    metadata: "Metadata check",
    lastSuccess: "Last successful check",
    entries: "Catalog entries",
    never: "Not checked yet",
    checked: "Metadata available",
    unchecked: "Needs verification",
    checkFailed: "Latest check failed",
    verify: "Verify Metadata",
    verifying: "Verifying Metadata…",
    verified:
      "Metadata access verified. The catalog count and last successful check have been updated.",
    verifyHint:
      "Verification crawls table and column metadata. It does not read rows or prove permission to run live queries.",
    verifyFailed:
      "Metadata verification failed. Check your datasets and Google access, reconnect if needed, then verify again. The previous successful check is unchanged.",
    actionFailed:
      "The visibility change failed. Reload connections to check the current state before trying again.",
    private: "Metadata is private to the connection owner.",
    shared: (project?: string) =>
      project
        ? `Metadata is published to members of ${project}.`
        : "Metadata is published to the workspace.",
    publish: "Publish Metadata",
    published: "Metadata published.",
    withdraw: "Withdraw Metadata",
    withdrawn: "Metadata withdrawn.",
    publishHint:
      "Publishing shares metadata with the configured project, or the workspace when no project is set. It does not grant access to data rows.",
    readOnly: "The connection owner with permission to manage knowledge can verify or publish it.",
    problems: {
      name: "Use 1–63 lowercase letters, numbers or hyphens for the connection name, beginning with a letter or number.",
      project: "Enter a Google Cloud project ID without spaces, up to 128 characters.",
      datasets:
        "Enter 1–50 dataset IDs using letters, numbers or underscores, separated by commas or new lines.",
      location: "Use up to 64 letters, numbers or hyphens for the location.",
      credential:
        "Enter an existing env:, keychain: or op:// credential reference, never the credential value.",
      limits:
        "Use whole numbers: 1–1024 GiB, 1–10,000 rows, 1–600 seconds and 1–720 refresh hours.",
    },
  },
  /** A GitHub app's repositories under Apps, and one repository's settings. */
  githubRepos: {
    title: "Repositories",
    back: "Apps",
    open: "Repositories",
    search: "Find a repository",
    loading: "Reading repositories",
    failed: "The repositories could not be read.",
    retry: "Retry",
    empty: "No repositories yet",
    checkAgain: "Check Again",
    noMatch: "No repository matches that search.",
    notListed:
      "GitHub did not list the installation's repositories, so only the ones this app names are shown.",
    truncated: "Only the first 1,000 repositories are shown.",
    columns: {
      repository: "Repository",
      review: "Automatic review",
      agent: "Answers",
      reads: "Other surfaces",
    },
    custom: "Custom",
    /** How a repository's automatic review reads, in the list and its choice. */
    review: {
      off: "Off",
      opened: "When opened",
      pushes: "On each push",
      both: "When opened and on each push",
    },
    follow: (what: string) => `App default (${what})`,
    noAgent: "No agent",
    /** Automatic review is on, and the store package of the agent that reviews is not installed. */
    notInstalled: (pkg: string) => `${pkg} not installed`,
    /** Opens that package in the Store, where Install adds it. */
    install: (pkg: string) => `Install ${pkg}`,
    readable: "Readable",
    ownRuns: "Own runs only",
    preview: {
      open: "Preview Guidance",
      hide: "Hide Guidance Preview",
      retry: "Retry",
      failed: "Repository guidance could not be read.",
      disabled: "Repository guidance is off.",
      empty: "No guidance files match this policy.",
      files: "Repository guidance files",
      commit: (sha: string) => `Default branch · ${sha}`,
      truncated: "Showing the first 128 files.",
      importSkill: {
        open: "Import into Library",
        project: "Destination project",
        choose: "Choose a project",
        create: "Create Draft",
        cancel: "Cancel",
        saving: "Creating draft…",
        view: "View Draft",
        failed: "The skill draft could not be created.",
      },
      kinds: {
        instruction: "Instructions",
        import: "Imported text",
        skill: "Skill",
        command: "Command",
        agent: "Listed only",
        skipped: "Skipped",
      },
      reasons: {
        refused: "Refused file",
        personal: "Personal file",
        "symbolic-link": "Symbolic link",
        "too-large": "File too large",
        binary: "Binary file",
        malformed: "Malformed file",
        unreadable: "File unreadable",
        overridden: "Overridden",
        "duplicate-name": "Duplicate name",
        "depth-limit": "Directory depth limit",
        "directory-limit": "Directory limit",
        "count-limit": "File count limit",
        "total-limit": "Total size limit",
        "import-outside-root": "Import outside repository",
        "import-depth-limit": "Import depth limit",
        "import-cycle": "Import cycle",
        "import-count-limit": "Import count limit",
      },
    },
    form: {
      review: "Automatic review",
      agent: "Answers a mention that names no agent",
      instructions: "Instructions for runs here",
      guidance: "Repository guidance",
      guidanceDefault: "Follow App Guidance",
      guidanceInstructions: "Read instructions from the repository",
      guidanceSkills: "Offer skills from the repository",
      reads: "Read before a run starts",
      readDiff: "The pull request's description and changed files",
      readIssues: "Issues it links in this repository",
      crossSurface: "Readable from other surfaces",
      crossSurfaceHint: "Off keeps this repository to runs on its own issues and pull requests.",
      keptBy: (apps: string[]) =>
        `${apps.join(", ")} keeps this repository to runs on its own issues and pull requests, for the whole workspace, whatever is set here.`,
      save: "Save",
      saving: "Saving…",
      reset: "Use App Defaults",
      saved: "Repository settings saved",
      wasReset: "Repository returned to the app's defaults",
      conflict: "These settings changed since you opened them. Reload to see them.",
      reload: "Reload",
      readOnly: "A workspace administrator changes repository settings.",
    },
  },
  /** A GitHub app's automation rules: what starts a session, and how it answers. */
  githubRules: {
    /**
     * What a rule's sessions answer with. Only a session on a pull request
     * can review, so the choice shows for pull request and check run rules.
     * Left unset, a pull request rule reviews and any other replies.
     */
    shape: {
      label: "Answers with",
      hint: "A review posts findings on the pull request. A reply is prose.",
      review: "Review",
      reply: "Reply",
    },
  },
  githubTabs: {
    repository: "Repository",
    address: "GitHub URL or #number",
    invalid: "Enter a GitHub URL, or a number and repository.",
    open: "Open GitHub Tab",
    failed: "GitHub evidence could not be read.",
    retry: "Retry",
    loading: "Reading GitHub evidence…",
    pull: "Pull request",
    issue: "Issue",
    github: "Open on GitHub",
    sections: "Review sections",
    changes: "Changes",
    findings: "Findings",
    files: "Changed files",
    noPatch: "GitHub did not provide a text patch for this file.",
    ci: "CI status",
    noCI: "No workflow runs reported for this head.",
    noFindings: "No findings pinned to this pull request.",
    description: "Description",
    comments: "Comments",
    previous: "Previous Page",
    next: "Next Page",
    openReview: "Open Review",
  },
  history: {
    title: "History",
    lede: "Every conversation and session, wherever it started: chat, GitHub, Slack or a schedule.",
    search: "Search history",
    searchHint: "Title, agent, repository or text",
    source: "Source",
    sources: {
      all: "All",
      chat: "Chat",
      github: "GitHub",
      slack: "Slack",
      scheduled: "Scheduled",
      assignments: "Assignments",
    },
    status: "Status",
    any: "Any",
    needs: "Needs you",
    running: "Running",
    failed: "Failed",
    today: "Today",
    yesterday: "Yesterday",
    thisWeek: "This week",
    untitled: "Untitled conversation",
    empty: "Nothing matches these filters.",
    emptyHint: "Start a conversation, or add agents from the Store, under Agents.",
    loading: "Loading…",
    more: "Show More",
  },
  pullRequests: {
    title: "Pull requests",
    running: "Running",
    waiting: "Waiting for review",
    done: "Done",
    intro: "Agent reviews across your repositories. The latest 100 reviews from the last 30 days.",
    search: "Search",
    searchHint: "Title, repository or number",
    status: "Status",
    all: "All statuses",
    repository: "Repository",
    repoHint: "owner/repository",
    agent: "Agent",
    board: "Board",
    list: "List",
    loading: "Loading reviews…",
    empty: "No pull requests match these filters.",
    counts: (errors: number, warnings: number, infos: number) =>
      `${errors} ${errors === 1 ? "error" : "errors"} | ${warnings} ${warnings === 1 ? "warning" : "warnings"} | ${infos} ${infos === 1 ? "note" : "notes"}`,
    ci: (state: string) => `CI: ${state}`,
  },
  workspaceFiles: {
    control: "Files",
    sharingFiles: (count: number) =>
      `${count} workspace ${count === 1 ? "file is" : "files are"} included. Review their contents before sharing.`,
    title: "Workspace",
    files: "Conversation Files",
    filter: "Find a file",
    newFile: "New File",
    import: "Import File",
    refresh: "Refresh Files",
    history: "File History",
    findVersions: "Find Versions",
    olderVersions: "Load Older Versions",
    noVersions: "No retained versions were found for this file.",
    versionAt: (version: number) => `Version ${version}`,
    versionRemoved: "Deleted",
    restoreVersion: "Restore",
    restoredVersion: "File version restored.",
    restoreDraft: "Save or discard this file’s draft before restoring.",
    create: "Create Draft",
    path: "File Path",
    pathHint: "For example: src/main.ts or notes/plan.md",
    invalidPath: "Use a relative file path without empty folders, . or .. segments.",
    duplicate: "That file is already open. Choose another path.",
    loading: "Loading conversation files",
    failed: "The files could not be read. Your unsaved drafts remain available.",
    retry: "Retry",
    empty: "Create a file, or import code and a .diff or .patch file to review.",
    select: "Choose a file to edit or review",
    noMatches: "No files match this search.",
    openFiles: "Open files",
    closeFile: (path: string) => `Close ${path}`,
    dirty: "Unsaved",
    saved: "Saved",
    save: "Save",
    saving: "Saving",
    discard: "Discard Draft",
    discardClose: "Discard and Close",
    cancel: "Cancel",
    closeDirty: "This file has unsaved changes. Save it or discard the draft before closing.",
    edit: "Edit",
    preview: "Preview",
    changes: "Changes",
    modes: "File view",
    download: "Download Draft",
    /** A file that is not text, such as a document: there is no draft, only the file. */
    downloadFile: "Download File",
    ask: "Ask Agent",
    publish: "Save as Artifact",
    publishHint:
      "Save your draft before saving this exact file as an immutable, versioned artifact.",
    published: (version: number) => `Saved as artifact version ${version}.`,
    openPublished: "Open Artifact",
    delete: "Delete File",
    deleteConfirm: (path: string) => `Delete ${path}? Published deliverables stay available.`,
    deleted: "File deleted.",
    readOnly: "These files are read-only for your current access or while agents are working.",
    retention: (days: number) =>
      `People and agents share these working files. They expire after ${days} days without use. Publish deliverables to keep them.`,
    draftHint:
      "Unsaved drafts stay in this conversation's open browser tab until you leave or reload.",
    leaveDrafts: "Leave this conversation and discard its unsaved file drafts?",
    conflict:
      "The saved file changed. Your draft is preserved. Compare the latest version before saving again.",
    compareLatest: "Compare Latest",
    useLatestBase: "Use Latest as Base",
    baseUpdated:
      "The latest saved version is now the base. Review and save your draft to replace it.",
    latestMissing: "The saved file was deleted. Download your draft or save it under a new path.",
    changed: "The saved file changed since you opened it.",
    tooLarge: "Files must be valid UTF-8 text without null bytes and at most 2 MiB.",
    staticHTML: "Static preview. Scripts, navigation, forms and network resources are disabled.",
    previewLarge: "This file is too large for a preview. Use the editor or download the file.",
    /** A document or picture whose bytes could not be read for its preview. */
    previewFailed: "This file could not be loaded.",
    reviewHint: "Review comments prepare a conversation message. Send it to ask an agent to act.",
    request: (path: string) =>
      `Please review the saved conversation file ${JSON.stringify(path)}. Requested changes: `,
    reviewComment: (path: string, line: number, side: string, text: string) =>
      `Review comment on ${JSON.stringify(path)}, ${side} line ${line}: ${text}`,
    reviewSource: (path: string, revision: string, dirty: boolean) =>
      `Review source: ${JSON.stringify(path)}. Saved revision: ${revision || "none"}.${dirty ? " Includes unsaved edits." : ""} The following bounded excerpt records the reviewed content.`,
    selectionRequest: (path: string, first: number, last: number, text: string) =>
      `Please review this selection from ${JSON.stringify(path)}, lines ${first}-${last}. The quoted content reflects my current editor draft:\n\n${JSON.stringify(text)}\n\nRequested changes: `,
  },
  workspace: {
    title: "Workspace",
    menu: "Workspace",
    sections: "Workspace sections",
    section: {
      sandboxes: "Sandboxes",
      files: "Files",
      scratchpads: "Scratchpads",
      memories: "Memories",
      artifacts: "Artifacts",
    },
    save: {
      action: "Save as Artifact",
      saving: "Saving",
      saved: (version: number) => `Saved as artifact version ${version}.`,
      failed: "It could not be saved as an artifact.",
      unsaved: "Save the scratchpad first.",
    },
    compare: {
      action: "Compare",
      with: (version: number) => `Compare with version ${version}`,
      title: (older: number, newer: number) => `Version ${older} to version ${newer}`,
      close: "Close Comparison",
      loading: "Loading both versions",
      failed: "The versions could not be compared.",
      notText: "Only text versions can be compared here. Download both to compare them.",
    },
    pane: {
      tabs: "Open items",
      open: "Open in Workspace",
      close: (label: string) => `Close ${label}`,
      expand: "Expand Workspace",
      collapse: "Show Conversation",
      split: "Show Two Tabs",
      splitFiles: "Files show in one tab at a time. Choose another tab to see beside it.",
      unavailable: "This item cannot be shown here.",
      kind: {
        sandboxes: "Sandboxes",
        sandbox: "Sandbox",
        files: "Files",
        file: "File",
        scratchpads: "Scratchpads",
        scratchpad: "Scratchpad",
        memories: "Memories",
        memory: "Memory",
        artifacts: "Artifacts",
        artifact: "Artifact",
        issue: "Issue",
        pull: "Pull Request",
        review: "Review",
      },
      pick: {
        files: "File",
        scratchpads: "Scratchpad",
        artifacts: "Artifact",
        sandboxes: "Sandbox",
        memories: "Memories",
      } as Record<string, string>,
    },
    memories: {
      hint: (isolated: boolean) =>
        isolated
          ? "Memory each run was given in its sandbox, at /project and /me, and what it kept. Change memory where it is kept."
          : "Memory reaches each run through its context; this deployment installs no memory files. Change memory where it is kept.",
      conversation: "This conversation draws on",
      session: "This session used and wrote",
      runs: "By message",
      none: "No memory yet.",
      noRuns: "No agent has run here yet.",
      hidden: (n: number) => `${n} more ${n === 1 ? "memory" : "memories"} you cannot read.`,
      loading: "Loading memories",
      failed: "Memories could not be read.",
      retry: "Retry",
      back: "All Memories",
      kind: {
        person: "Your memory",
        project: "Project memory",
        agent: "Agent memory",
      } as Record<string, string>,
      workspace: "Workspace",
      head: (version: number, files: number) =>
        version > 0 ? `Version ${version}, ${files} ${files === 1 ? "file" : "files"}` : "Empty",
      readOnly: "read only",
      runsUsing: (n: number) => `${n} ${n === 1 ? "run" : "runs"}`,
      versionsUsed: (versions: number[]) =>
        versions.length ? `Used version ${versions.join(", ")}` : "In context only",
      commits: (versions: number[]) => `Wrote version ${versions.join(", ")}`,
      wrote: "Wrote memory",
      proposals: (n: number) => `${n} ${n === 1 ? "proposal" : "proposals"} to review`,
      notes: (n: number) => `${n} ${n === 1 ? "note" : "notes"} drawn`,
      installed: (version: number) => `Given version ${version}`,
      inContext: "In its context",
      committed: (version: number) => `Kept its changes as version ${version}`,
      dropped: (n: number) => `${n} ${n === 1 ? "change" : "changes"} not kept`,
      notesTitle: "Notes it drew",
      edit: "Open Memory",
    },
    scratchpads: {
      hint: "Named notes beside this conversation. Its agents read them as scratch:<name>; only people change them.",
      new: "New Scratchpad",
      name: "Name",
      nameHint: "For example: Launch plan",
      create: "Create",
      cancel: "Cancel",
      empty: "No scratchpads yet. Create one to keep notes the agents here can read.",
      loading: "Loading scratchpads",
      failed: "The scratchpads could not be read.",
      retry: "Retry",
      back: "All Scratchpads",
      save: "Save",
      saving: "Saving",
      saved: "Saved",
      unsaved: "Unsaved",
      edit: "Edit",
      preview: "Preview",
      rename: "Rename",
      renameTo: "New name",
      delete: "Delete",
      deleteConfirm: (name: string) => `Delete the scratchpad ${name}? This cannot be undone.`,
      deleted: "Scratchpad deleted.",
      conflict:
        "Someone changed this scratchpad, or that name is taken. Your draft is kept; reload to see theirs.",
      reload: "Reload Latest",
      limit: (n: number, max: number) => `${n} of ${max} scratchpads`,
      readOnly: "These scratchpads are read only for your access.",
      agentPath: (name: string) => `Agents read this as scratch:${name}`,
      leaveDrafts: "Leave this conversation and discard its unsaved scratchpad drafts?",
    },
    sessionSandbox: "Session sandbox",
    sessionHint: (isolated: boolean) =>
      isolated
        ? "Every agent run in this conversation leases a sandbox of its own. It starts from these files at /work and copies back what it changed when it ends."
        : "This deployment runs no isolated sandbox. Agent tools work directly in these files on the server.",
    size: (bytes: number) =>
      bytes < 1024
        ? `${bytes} B`
        : bytes < 1048576
          ? `${(bytes / 1024).toFixed(1)} KB`
          : `${(bytes / 1048576).toFixed(1)} MB`,
    sessionStats: (files: number, size: string) =>
      `${files} ${files === 1 ? "file" : "files"}, ${size}`,
    runFiles: (count: number) => `${count} ${count === 1 ? "file" : "files"}`,
    openFiles: "Open Files",
    runs: "Agent runs",
    noRuns: "No agent has run in this conversation yet.",
    moreRuns: "Older runs are not listed. Activity has every run.",
    loading: "Loading sandboxes",
    failed: "The sandboxes could not be read.",
    retry: "Retry",
    back: "All Sandboxes",
    isolated: "Isolated",
    unisolated: "Unisolated",
    mounts: "Mounted",
    mountKind: {
      session: "Session files",
      person: "Requester's memory",
      project: "Project memory",
      agent: "Agent memory",
    } as Record<string, string>,
    readOnly: "read only",
    filesLeft: "Files it left",
    noFiles: "This run left no file changes.",
    moreFiles: (count: number) => `${count} more ${count === 1 ? "file" : "files"} not listed.`,
    removed: "Removed",
    conflicts: "Changes not copied back",
    conflictHint: "Someone changed these files after the run loaded them, so their edit was kept.",
    downloadRefusedCopy: (path: string) => `Download Run Copy of ${path}`,
    openFile: (path: string) => `Open ${path}`,
    openActivity: "Open in Activity",
    artifactsHint: "Saved, versioned results from this conversation.",
    artifactsEmpty: "Nothing has been saved as an artifact here yet.",
    artifactsFailed: "The artifacts could not be read.",
    artifactVersion: (version: number) => `Version ${version}`,
    openArtifact: "Open",
  },
  accentPresets: {
    workspace: "Workspace",
    red: "Red",
    yellow: "Yellow",
    green: "Green",
    purple: "Purple",
    blue: "Blue",
    teal: "Teal",
  },
  outcomeLearning: {
    skill: "Save as Skill",
    remember: "Remember a Decision",
    skillTitle: "Review Skill Draft",
    decisionTitle: "Review Decision Memory",
    scope: "Destination",
    personal: "Personal",
    project: "Current Project",
    name: "Skill Name",
    purpose: "Purpose",
    steps: "Instructions",
    inputs: "Inputs",
    outputs: "Outputs",
    decision: "Recorded Decision",
    text: "Reviewed Memory",
    reviewHint:
      "Review the whole text for its destination audience. Private sources and hidden execution details are not copied automatically.",
    noExternalApproval:
      "This remembers a human-reviewed decision. It grants no tool or external action approval.",
    draftHint:
      "Saved as a draft with no tools. Test and publish the exact revision before using it.",
    createDraft: "Create Skill Draft",
    approveRemember: "Approve Decision and Remember",
    cancel: "Cancel",
    loading: "Loading Current Outcome",
    saving: "Saving",
    retry: "Retry",
    failed: "The outcome could not be loaded or saved. Your review remains available.",
    stale:
      "The outcome or its audience changed. Reload it and review the current snapshot before saving.",
    skillSaved: "The new tool-free skill draft is saved.",
    memorySaved: "Decision approved and remembered.",
    openSkill: "Open Skill Draft",
    openMemory: "Open Memory",
    close: "Close",
    noProject: "Project learning requires ordinary ownership of the current shared project.",
  },

  agentOperations: {
    directoryStates: {
      ready: "Ready",
      working: "Working",
      waiting_on_people: "Waiting on people",
      watching: "Watching",
      needs_review: "Needs review",
      paused: "Paused",
      failed: "Needs attention",
    },
    more: "Agent actions",
    build: "Build With the Builder",
    newAgent: "New Agent",
    search: "Find an agent",
    searchAmong: (count: number) => `Find among ${count} agents`,
    builtin: "Built-in",
    customized: "Customized",
    updateAvailable: "Update available",
    packageHint:
      "Maintained by Humagen. Change it like any agent; a newer version never overwrites your changes.",
    workspaceDefault: "Workspace default",
    noDescription: "No description or prompt yet.",
    runs: "Runs (24h)",
    success: "Success",
    median: "Median",
    spend: "Spend (24h)",
    working: "Working",
    waiting: "Waiting",
    draft: "Draft",
    pausedByAdmin: "Paused by an admin",
    skillsReview:
      "Default skills require review against the current agent revision before work can run.",
    reviewSkills: "Review Default Skills",
    reviewDrafts: "Review drafts",
    addAssignment: "Add Assignment",
    pauseAll: "Pause All",
    resumeAll: "Resume All",
    filter: "Operational state",
    all: "All states",
    title: "Agent Operations",
    loading: "Reading operational state",
    failed: "Operational state could not be read. Retry to refresh it.",
    manager: (name: string) => `Manager: ${name}`,
    lastRun: "Open Last Run",
    /** Opens the agent network at this agent's handoffs. */
    handoffs: "Open Handoffs",
    /** The Agents table (RFC 0019): each agent's job, health, last day and manager. */
    table: {
      agent: "Agent",
      health: "Health",
      day: "Last 24h",
      manager: "Manager",
      /** An agent's job, a Tag beside its name. The workspace's own agents carry none. */
      jobs: {
        coordinator: "Coordinator",
        approval: "Approval",
        housekeeper: "Housekeeper",
        skill_runner: "Skill runner",
        specialist: "Specialist",
      },
      /** Answers rated down with a reason that wait on Agent > Evals. */
      flagged: (n: number, more = false) => `${n}${more ? "+" : ""} flagged`,
      /** Health that could not be read, which is never healthy. */
      unknown: "Unknown",
      runs: (n: number) => (n === 1 ? "1 run" : `${n} runs`),
      succeeded: (percent: number) => `${percent}% succeeded`,
      working: (n: number) => `${n} working`,
      waiting: (n: number) => `${n} waiting`,
      /** No run in the last day: when it last ran, in words. */
      lastRan: (when: string) => `Last ran ${when}`,
      noRuns: "No runs",
      noManager: "None",
      empty: "No agents yet",
      noMatch: (query: string) => `No agent matches “${query}”.`,
    },
    states: {
      ready: "Ready",
      working: "Working",
      waiting_on_people: "Waiting on People",
      watching: "Watching",
      needs_review: "Needs Review",
      paused: "Paused",
      failed: "Needs Attention",
    },
  },
  agentStore: {
    title: "Store",
    search: "Search the Store",
    searchAmong: (n: number) => `Find among ${n} ${n === 1 ? "item" : "items"}`,
    /** What an item is: one agent, or a team of agents installed together. */
    kindFilter: "Kind",
    kinds: { all: "All", agent: "Agents", team: "Teams" },
    kindTag: (agents: number) => (agents === 1 ? "Agent" : `Team of ${agents} agents`),
    noMatch: (query: string) =>
      query ? `Nothing in the Store matches “${query}”` : "Nothing in the Store of this kind",
    showAll: "Show All",
    /** A system by its name alone, in "Connect GitHub". */
    surface: (surface: string) =>
      ({ github: "GitHub", slack: "Slack" })[surface] ??
      surface.charAt(0).toUpperCase() + surface.slice(1),
    installed: "Installed",
    install: "Install",
    restore: "Restore Missing",
    installing: "Installing…",
    remove: "Remove",
    removing: "Removing…",
    failed: "The store could not be read. Reload to try again.",
    empty: "Nothing in the Store yet",
    version: (version: string) => `Version ${version.replace(/^sha256:/, "").slice(0, 7)}`,
    missing: (names: string[]) => `Missing: ${names.join(", ")}. Install again to restore.`,
    taken: (names: string[]) =>
      `${names.join(", ")} ${names.length === 1 ? "is the name of one of your agents" : "are names of your agents"}. Rename ${names.length === 1 ? "it" : "them"} to install.`,
    customized: (names: string[]) =>
      `${names.join(", ")} ${names.length === 1 ? "has" : "have"} changes made in this workspace.`,
    removeQuestion: (title: string, customized: string[]) =>
      `Remove ${title}? Its agents are retired; their history stays.${customized.length ? ` Changes to ${customized.join(", ")} stay in ${customized.length === 1 ? "its" : "their"} history too.` : ""}`,
    installedNote: (names: string[]) => `Added ${names.join(", ")}.`,
    removedNote: (names: string[]) => `Retired ${names.join(", ")}. Their history stays.`,
    uses: "What each agent is granted",
    needs: "Needs",
    modelName: (provider: string, model: string) => `${provider} / ${model}`,
    connector: (surface: string) =>
      ({ github: "GitHub connection", slack: "Slack connection" })[surface] ??
      `${surface} connection`,
    toolServer: (name: string) => `${name} tool server`,
    // The catalog and a package's own page.
    notFound: (name: string) => `The store has no package named ${name}.`,
    incomplete: "Incomplete",
    changed: "Changed Here",
    nameTaken: "Name Taken",
    agentCount: (n: number) => `${n} ${n === 1 ? "agent" : "agents"}`,
    agents: "Agents",
    runsOn: "Runs on",
    // One line for a model and the ones tried after it, in order.
    modelChain: (names: string[]) => names.join(", then "),
    everyAgentTools: "Every agent may use",
    callsNamed: (names: string[]) => `Hands work to ${names.map((n) => `@${n}`).join(", ")}`,
  },
  agentSetup: {
    title: "New Agent",
    lede: "Review its role, context and actions, then test the inactive draft before activation.",
    steps: ["Role & Scope", "Work & Permissions", "Review & Test"],
    name: "Agent Name",
    nameHint: "A unique lowercase name with letters, numbers and hyphens.",
    description: "Description",
    template: "Starting Template",
    roles: { analyst: "Analyst", writer: "Writer", coordinator: "Coordinator" },
    project: "Access",
    projectHint: "Who can see the agent and read its specification. Private keeps it to you.",
    provider: "Model Provider",
    workspaceModelPolicy: "Workspace Model Policy",
    model: "Model",
    modelHint:
      "Choose a registered provider and a real model. The test verifies access; registration alone does not verify credentials.",
    noModels: "No real provider is registered. Configure a provider before testing this agent.",
    models: "Open Model Settings",
    instructions: "Instructions",
    skills: "Published Default Skills",
    sources: "Context Sources",
    noSources: "No readable sources are available in this project chain.",
    tools: "Allowed Actions",
    toolsHint:
      "Only selected tools are granted. Tests require a separate recorded approval for every action.",
    toolNames: {
      file_list: "List Files",
      file_read: "Read Files",
      file_write: "Write Files",
      publish_artifact: "Publish Deliverables",
      record_outcome: "Record Outcomes",
      source_search: "Search Connected Accounts",
    },
    reviewerSaved: "A reviewer is saved",
    manager: "Reviewer or Manager",
    managerHint:
      "Choose a person by name or handle. Eligibility follows the saved reviewer list and native approval rules.",
    searchPeople: "Find a Reviewer",
    noReviewer: "No Selected Reviewer",
    selfApproval: "Allow Me to Approve My Own Actions",
    selfHint:
      "This explicit agent setting applies to test and future approvals. Every action still needs an actual approval when policy requires one.",
    reviewerNeeded:
      "A different authorized reviewer must approve this test’s actions. You can share its conversation, or stop the test and correct the draft’s approval settings.",
    policy: "Action Policy",
    draftPolicy: "Draft Choice",
    policyUnknown:
      "Current inherited policy could not be read. Retry to review it; the server still enforces every restriction.",
    policyHint: "Inherited restrictions still apply. A local Allow cannot override Never above it.",
    inherit: "Inherit",
    levels: { allow: "Allow", ask: "Ask", never: "Never" },
    categories: {
      read_context: "Read Context",
      write_files: "Write Files",
      publish_artifacts: "Publish Deliverables",
      external_messages: "Send External Messages",
      call_agents: "Call Other Agents",
      other: "Other Actions",
    },
    budget: "Daily Budget (USD)",
    lease: "Per-run Budget (USD)",
    budgetHint:
      "Zero inherits the workspace’s limit. The server applies stricter limits above this agent.",
    budgetReadOnly: "You can use inherited budgets. Changing a cap requires billing permission.",
    addAssignment: "Add Starter Assignment",
    removeAssignment: "Remove Starter Assignment",
    goal: "Goal",
    doneWhen: "Done When",
    trigger: "Trigger",
    manual: "On Request",
    cron: "Schedule",
    sourceChange: "Source Changes",
    cronExpression: "Cron Schedule",
    triggerSource: "Source to Watch",
    assignmentHint:
      "The starter assignment stays inactive until the setup is approved. Additional assignments can be added after activation.",
    next: "Next",
    back: "Back",
    cancel: "Cancel",
    save: "Save Inactive Draft",
    saving: "Saving",
    resume: "Resume Setup",
    edit: "Correct Draft",
    saveCorrection: "Save Correction",
    test: "Run Dry Run",
    testRequest: "Test Request",
    testPlaceholder: "Ask the agent to demonstrate its role with a small, safe task.",
    testHint:
      "This runs the saved revision through the configured provider. Tool grants, budgets, Never rules and workspace pause still apply.",
    openTest: "Open Test Conversation",
    activate: "Activate Agent",
    ready: "The agent is active.",
    saved: "Saved Progress",
    failed: "The setup could not be loaded or changed. Your saved progress is retained.",
    phaseFailed: (phase: string) =>
      `Setup stopped after ${phase}. Resume Setup retries the next unsaved step.`,
    locked:
      "The saved project, budgets and starter assignment stay fixed. Correct the specification and run a fresh test before activation.",
    stopBeforeEdit: "Stop or finish the current test before correcting the draft.",
    phase: {
      reserved: "Name Reserved",
      created: "Inactive Agent Created",
      home: "Project Saved",
      skills: "Published Skills Saved",
      controls: "Controls Saved",
      policy: "Action Policy Saved",
      budget: "Budget Saved",
      assignment: "Starter Assignment Saved",
      configured: "Ready to Test",
      amending: "Saving Correction",
      activating: "Activating",
      ready: "Active",
    },
  },

  preferences: {
    platformAgents: {
      title: "Platform agents",
      workspace: "Workspace-created agents",
      /** The one place that says which agent does each workspace job (Workspace settings). */
      assignments: "Assignments",
      /** Agents the workspace turns to by default, each for one job. */
      defaults: "Default agents",
      /** Jobs that run on their own after something happens. */
      hooks: "Hooks",
      coordinatorHint: "Answers a message that names no agent.",
      approvalHint: "Decides approvals in sessions set to Auto.",
      modelSettings: (agent: string) => `Model settings for ${agent}`,
      unconfigured: "Not configured",
      coordinator: "Coordinator",
      specialist: "Specialist",
      roles: {
        approver: "Approval",
        "humagen-writer": "Writing",
        "humagen-analyst": "Analysis",
        "code-reviewer": "Code review",
        "security-reviewer": "Security review",
        "architect-reviewer": "Architecture review",
        "qa-reviewer": "QA review",
        "skill-runner": "Skills",
        housekeeper: "Housekeeping",
      },
      /** The row under a job a switch turned on: which agent does it. */
      agentFor: (job: string) => `${job} agent`,
      /** What a job started and spent over the last 7 days (RFC 0019). */
      week: (runs: number, spend: string) =>
        `${runs} ${runs === 1 ? "run" : "runs"} and ${spend} in the last 7 days.`,
      requirements: "Agent requirements",
      requireInstructions: "Require agent instructions",
      requiredTools: "Required tool names",
      toolsHint: "Separate tool names with commas. The agent must declare every tool.",
      saveRequirements: "Save requirements",
      chooseEligible: "Choose an agent that meets these requirements or clear the assignment.",
      assignmentPaused: "This agent no longer meets the requirements.",
      tooManyTools: "Enter up to 32 tool names.",
      naming: {
        label: "Session naming",
        hint: "Names a session after its first turn.",
        /** Every session is named on small models when no agent is chosen. */
        none: "Automatic",
      },
      memory: { label: "Memory", hint: "Proposes notes after each turn.", none: "No agent" },
      triage: {
        label: "Alert triage",
        hint: "Suggests a cause and next step when an alert opens.",
        none: "Use rules",
      },
      memoryReview: {
        label: "Keep personal notes automatically",
        hint: "Shared notes still need approval. Notes containing personal data are refused.",
      },
    },
    openFor: (name: string) => `Preferences for ${name}`,
    /** Said after the name the account button shows, to say what it opens. */
    open: "preferences",
    typeface: "Typeface",
    typefaceDescription:
      "IBM Plex Sans for reading. IBM Plex Mono for files and technical details.",
  },
  /** The reader's own views of their notifications, and what they do to one or many. */
  inboxViews: {
    label: "Views",
    inbox: "Inbox",
    unread: "Unread",
    hidden: "Hidden",
    done: "Done",
    markRead: "Mark Read",
    markUnread: "Mark Unread",
    hide: "Hide",
    unhide: "Unhide",
    delete: "Delete",
    markAllRead: "Mark All Read",
    selectAll: "Select All",
    clear: "Clear",
    select: (subject: string) => `Select ${subject}`,
    selected: (n: number) => `${n} selected`,
    actions: (subject: string) => `Actions for ${subject}`,
    bulk: "Selected notifications",
    undo: "Undo",
    dismissNote: "Dismiss",
    hiddenDone: (n: number) => (n === 1 ? "Moved to Hidden." : `${n} moved to Hidden.`),
    deletedDone: (n: number) => (n === 1 ? "Notification deleted." : `${n} notifications deleted.`),
    readAllDone: (n: number) => (n === 1 ? "1 marked read." : `${n} marked read.`),
    nothingUnread: "Nothing unread here.",
    failed: "That did not go through.",
    skipped: (n: number, reason: string) =>
      n === 1 ? `One was left as it was: ${reason}.` : `${n} were left as they were. ${reason}.`,
    /** Under a message the reader hid. */
    hiddenNote: "Hidden for you. Others still see it.",
    empty: {
      inbox: ["You're all caught up", "New approvals, alerts and updates land here."],
      unread: ["Nothing unread", "Opening a notification marks it read."],
      hidden: ["Nothing hidden", "What you hide moves here. Others still see it."],
      done: ["Nothing done yet", "What was handled or dismissed for everyone lands here."],
    } as Record<"inbox" | "unread" | "hidden" | "done", [string, string]>,
  },
  inboxControls: {
    search: "Search notifications",
    filter: "Filter updates",
    notificationFilter: "Filter notifications",
    filters: "Notification filters",
    filterButton: "Filter",
    status: "Status",
    type: "Type",
    reset: "Reset",
    done: "Done",
    all: "Everything",
    loadedHint: "Load more to include older notifications in your search.",
  },
  catalog: {
    title: "Catalog",
    description:
      "Find tables and files in connected systems. Metadata describes what exists; reading content still requires your own access.",
    search: "Search Catalog",
    query: "Search tables, columns and files",
    connector: "Connector",
    all: "All connectors",
    empty: "No catalog entries",
    emptyHint:
      "Add a catalog connection in Connections. Its owner can verify access and publish metadata for the project.",
    noMatch: "No entries match your search.",
    loading: "Loading catalog",
    failed: "The catalog could not be loaded.",
    actionFailed: "The connector could not be updated.",
    publish: "Publish Metadata",
    withdraw: "Withdraw Metadata",
    crawl: "Crawl Now",
    private: "Only you",
    published: "Shared with project",
    schema: "Columns",
    error: "Last crawl failed",
    count: "entries",
    more: "Showing up to 50 entries. Search to narrow the results.",
  },
  sourceCatalog: {
    title: "New Source",
    description: "Choose where the information lives, then how agents read it.",
    available: "Collect a copy",
    storageHint: "Collect UTF-8 text files from a bucket prefix with your own credential.",
    catalogAndLive: "Catalog and live queries",
    collectAndCatalog: "Collection and metadata",
    moreProviders: "Other providers",
    manual: "Text files or pasted content",
    manualHint: "A searchable collection you manage. Upload UTF-8 text, Markdown, CSV or JSON.",
    drive: "Google Drive",
    driveHint: "Google Docs and text files in the selected folder. Query live or collect a copy.",
    onedrive: "OneDrive",
    onedriveHint:
      "Text, Markdown, CSV, JSON and HTML files in the selected folder. Query live or collect a copy.",
    onedriveOrigin: "OneDrive folder ID, or root",
    notion: "Notion",
    notionHint:
      "Text from a selected page and supported nested blocks. Query live or collect a copy.",
    connectorRequired: "Connector required",
    warehouseHint: "Available through a registered connector or a separately configured MCP tool.",
    mcp: "MCP tools",
    mcpHint:
      "Query a connected system through a configured tool. Tool queries do not create a synced source copy.",
    slackHint:
      "Live search through an approved MCP app, or permitted channel collection through a connector. Channel ingestion is not configured here yet.",
    cadence: "Refresh cadence",
    onDemand: "On demand",
    scheduled: "Scheduled",
    everyMinutes: "Every (minutes)",
    refreshTitle: "Access and refresh",
    refreshHint:
      "Live query reads the provider when you search. A collected copy refreshes on demand or on a schedule. Queries still check your own provider access. Continuous push updates require a connector that supports them.",
    formatsHint: "PDF and Office extraction is not available in text-source uploads.",
    back: "Choose Another Provider",
    catalog: {
      title: "Data catalog",
      label: "Connected catalog",
      search: "Search catalog tables",
      searchPlaceholder: "Filter tables and columns",
      crawl: "Crawl",
      crawling: "Crawling…",
      publish: "Publish",
      withdraw: "Withdraw",
      published: "Published",
      private: "Private",
      entries: (count: number) => `${count} ${count === 1 ? "table" : "tables"}`,
      crawled: (ago: string) => `Crawled ${ago}`,
      columns: (path: string) => `Columns of ${path}`,
      failed: "The catalog action could not be completed.",
    },
  },
  /** Agents › Knowledge: corpora, named bodies of knowledge that hold sources. */
  corpora: {
    title: "Knowledge",
    newCorpus: "New Corpus",
    empty: "No corpora yet",
    emptyHint:
      "A corpus is a named body of knowledge. Add sources to it, then give it to an agent.",
    loadFailed: "Knowledge could not be loaded.",
    edit: "Edit",
    delete: "Delete",
    deleteAsk: (name: string) => `Delete ${name}? Its sources stay.`,
    deleteAction: "Delete Corpus",
    deleted: (name: string) => `${name} deleted`,
    isolated: "Isolated",
    shared: "Shared",
    openCorpus: "Open Corpus",
    openGraph: "Open Graph",
    openTypes: "Open Types",
    labels: {
      title: "Label",
      public: "Public",
      internal: "Internal",
      confidential: "Confidential",
      restricted: "Restricted",
      meaning: "Confidential and restricted content stays in each reader's private conversation.",
      purpose: "Purpose",
      purposeHint: "Why agents may read it, such as payroll questions.",
      adminNeeded: "A workspace admin must grant a restricted corpus to agents.",
      graphSearch: "Search the graph too",
      graphSearchHint: "Adds documents whose names, owners or systems match.",
    },
    links: {
      title: "Graph",
      shared: "Link with other shared corpora",
      sharedHint: "Its documents and systems merge with theirs in the workspace graph.",
    },
    changed: "Someone else changed this corpus. It has been reloaded, try again.",
    failed: "That did not work. Try again.",
    notFound: (name: string) => `No corpus named ${name}`,
    back: "Knowledge",
    unfiled: (n: number) => `${n} ${n === 1 ? "source is" : "sources are"} not in a corpus`,
    form: {
      newTitle: "New corpus",
      editTitle: (name: string) => `Edit ${name}`,
      title: "Title",
      nameIs: (name: string) => `Name: ${name}`,
      name: "Name",
      nameHint: "Lowercase letters, digits and dashes.",
      description: "Description",
      readers: "Who can read it",
      onlyMe: "Only me",
      workspace: "Everyone in the workspace",
      chosen: "People and projects",
      people: "People",
      projects: "Projects",
      add: "Add",
      none: "None yet.",
      create: "Create Corpus",
      /** The sources a new corpus starts with, chosen as it is made. */
      sources: "Sources",
      sourcesHint:
        "What it searches. Pick sources already in the workspace and systems already connected; you can connect a new system or upload files once it is made.",
      noSources:
        "Nothing is in the workspace yet. Connect a system or upload files once it is made.",
      save: "Save",
      cancel: "Cancel",
      created: (name: string) => `${name} created`,
      saved: "Saved",
    },
    tabs: {
      sources: "Sources",
      search: "Search",
      graph: "Graph",
      types: "Types",
      evals: "Evals",
      access: "Access",
    },
    graph: {
      health: (parts: string[]) => parts.join(" | "),
      documents: (n: number) => `${n} ${n === 1 ? "document" : "documents"}`,
      systems: (n: number) => `${n} ${n === 1 ? "system" : "systems"}`,
      people: (n: number) => `${n} ${n === 1 ? "person" : "people"}`,
      unowned: (n: number) => `${n} unowned`,
      stale: (n: number) => `${n} stale`,
      built: (ago: string) => `built ${ago}`,
      notBuilt: "not built yet",
      more: "Showing the first 200.",
      rebuild: "Rebuild",
      rebuilt: "Graph rebuilt",
      empty: "Nothing in the graph yet",
      failed: "The graph could not be loaded.",
      noOwner: "No owner",
      you: "You",
      someone: "Someone",
      states: { suggested: "Suggested", confirmed: "Confirmed", unowned: "Unowned" },
      staleLabel: "Stale",
      reasons: {
        old: "old",
        unowned: "no owner",
        out_of_date: "sync failed",
        superseded: "superseded",
      } as Record<string, string>,
      confirm: "Confirm",
      handOff: "Hand Off",
      decline: "Decline",
      confirmed: (name: string) => `You own ${name}`,
      declined: (name: string) => `${name} declined`,
      handedOff: (name: string, to: string) => `${name} handed to ${to}`,
      handOffTitle: (name: string) => `Hand off ${name}`,
      to: "New owner",
      workspaceTitle: "Knowledge graph",
      openWorkspace: "Graph",
      nodes: (n: number) => `${n} ${n === 1 ? "node" : "nodes"}`,
      relations: (n: number) => `${n} ${n === 1 ? "relation" : "relations"}`,
      howBuilt: "A corpus's owner builds its part with Rebuild on the corpus's Graph tab.",
      openKnowledge: "Open Knowledge",
      retry: "Retry",
    },
    types: {
      declared: "Types",
      none: "No types yet.",
      properties: "Properties",
      relations: "Relations",
      relation: (name: string, to: string, many: boolean) =>
        `${name} ${to}${many ? " (many)" : ""}`,
      infer: "Propose From Warehouse",
      proposed: "Proposed",
      acceptSelected: "Accept Selected",
      acceptAll: "Accept All",
      discard: "Discard",
      accepted: "Types accepted",
      discarded: "Proposal discarded",
      inferred: "Types proposed",
      editJson: "Edit as JSON",
      json: "Ontology (JSON Schema)",
      save: "Save Types",
      saved: "Types saved",
      badJson: "That is not valid JSON.",
    },
    evals: {
      loadFailed: "Evals could not be loaded.",
      noAccess: "You do not have access to evals",
      none: "No eval suite yet",
      noCases: "No cases yet",
      cases: "Cases",
      runs: "Runs",
      addCase: "Add Case",
      newCase: "New case",
      query: "Question",
      queryHint: "What someone would search this corpus for.",
      expect: "Documents it should return",
      expectHint: "Titles, separated by commas. One in the top results passes.",
      save: "Save Case",
      cancel: "Cancel",
      added: "Case added",
      remove: "Remove",
      removeCase: (query: string) => `Remove the case: ${query}`,
      removed: "Case removed",
      lastCaseAsk: (name: string) =>
        `This is the last case. Removing it deletes ${name} and its runs.`,
      run: "Run Evals",
      started: "Run started",
      deleteSuite: "Delete Suite",
      deleteAsk: (name: string) => `Delete ${name}? Its cases and runs go with it.`,
      deleted: (name: string) => `${name} deleted`,
      status: { running: "Running", passed: "Passed", failed: "Failed", errored: "Errored" },
      casePassed: "Passed",
      caseMissed: "Missed",
      caseErrored: "Errored",
      rank: (n: number) => `Rank ${n}`,
      noRuns: "Not run yet.",
      passedOf: (passed: number, total: number) => `${passed} of ${total} passed`,
      progress: (done: number, total: number) => `${done} of ${total} cases done`,
      when: "Started",
      result: "Result",
      state: "Status",
      recall: "Recall",
      precision: "Precision",
      ndcg: "nDCG",
    },
    noSources: "No sources yet",
    /** Who reads a corpus, as its card's tag. */
    reach: {
      onlyYou: "Only you",
      everyone: "Everyone",
      shared: "Shared",
      sharedWithYou: "Shared with you",
    },
    addSource: "Add Source",
    holds: { files: "Files", references: "References", records: "Records" },
    status: {
      ready: "Ready",
      syncing: "Syncing",
      failed: "Failed",
      missing: "Missing",
      hidden: "Hidden",
    },
    // How fresh a source is, from its syncs. Not the Graph tab's stale, which is about one document.
    freshness: {
      state: {
        fresh: "Fresh",
        stale: "Stale",
        syncing: "Syncing",
        failed: "Failed",
        never: "Never synced",
      },
      // A corpus card says the worst state among its sources.
      rollup: {
        fresh: "Sources fresh",
        stale: "Source stale",
        syncing: "Source syncing",
        failed: "Source failed",
        never: "Source never synced",
      },
      synced: (when: string) => `Last synced ${when}`,
    },
    hidden: "A source you cannot see",
    hiddenToOwner: "You can no longer see this source",
    remove: "Remove",
    removed: (name: string) => `${name} removed`,
    undo: "Undo",
    added: (name: string) => `${name} added`,
    add: {
      title: "Add source",
      existing: "Existing",
      new: "New",
      addOne: "Add",
      addTo: (name: string) => `Add ${name}`,
      upload: "Upload Files",
      back: "Back",
      files: "Files",
      uploadAction: "Upload and Add",
      uploadName: (corpus: string) => `${corpus}-files`,
      snowflakeName: (corpus: string) => `${corpus}-snowflake`,
      skipped: (why: string) => `Some files were skipped: ${why}`,
    },
    providers: {
      manual: "Uploads",
      drive: "Google Drive",
      notion: "Notion",
      s3: "Amazon S3",
      gcs: "Google Cloud Storage",
      bigquery: "BigQuery",
      snowflake: "Snowflake",
    } as Record<string, string>,
    access: {
      owner: "Owner",
      readers: "Readers",
      you: "You",
      onlyOwner: "Only the owner",
      handOff: "Hand Off",
      handOffTo: "New owner",
      handedOff: (name: string) => `Handed to ${name}`,
    },
    search: {
      label: "Search this corpus",
      action: "Search",
      searching: "Searching…",
      none: "Nothing matches.",
      failed: "The search failed.",
      warning: (member: string, cause: string) => `${member} could not be searched: ${cause}`,
      graph: "The workspace graph",
    },
    agents: {
      title: "Agents",
      none: "No agents yet.",
      hint: "An agent uses it once its tools include corpus_search and corpus_query.",
      add: "Add",
    },
    login: {
      connect: "Connect Your Login",
      forget: "Forget My Login",
      forgotten: "Login forgotten",
      connected: "Your login is connected",
      unavailable: "Logins are not set up here",
      title: (name: string) => `Your login to ${name}`,
      kind: "Give it as",
      ref: "A reference",
      refLabel: "Reference",
      refHint: "Such as op://vault/item/token",
      value: "The token",
      valueLabel: "Token",
      save: "Save Login",
      saved: "Login saved",
      done: "Done",
    },
    snowflake: {
      account: "Account",
      accountHint: "Such as myorg-myaccount",
      database: "Database",
      warehouse: "Warehouse",
      role: "Role (optional)",
      tokenType: "People sign in with",
      oauth: "OAuth",
      pat: "Programmatic access token",
      create: "Save and Add",
    },
    file: {
      title: "Add to a corpus",
      corpus: "Corpus",
      sources: "Sources",
      action: "Add to Corpus",
      noCorpus: "You own no corpus yet.",
      filed: (n: number, corpus: string) =>
        `${n} ${n === 1 ? "source" : "sources"} added to ${corpus}`,
    },
  },
  projectWork: {
    hint: "Follow the work, open a conversation, and pick up where it left off.",
    filterLabel: "Filter project conversations",
    filter: {
      all: "All",
      running: "In Progress",
      attention: "Needs Attention",
      finished: "Finished",
    },
    status: { running: "In progress", attention: "Needs attention", finished: "Finished" },
    loadedOnly: "Filters apply to the conversations loaded below. See More includes older work.",
    scheduled: "Scheduled",
    empty: "A place to move work forward",
    noMatch: "No loaded conversations match this filter.",
    failed: "Conversations could not be loaded",
    failedHint: "Try again to see the work in this project.",
    retry: "Try Again",
    loadingMore: "Loading…",
    moreFailed:
      "Older conversations could not be loaded. Your current list is still available. Try See More again.",
  },
  navigation: {
    customize: "Customize",
    more: "More",
    groups: { work: "Work", build: "Build" },
    newConversation: "New",
    updates: "Updates",
    people: "People",
    schedules: "Schedules",
    account: (name: string) => `You: ${name}`,
    projects: "Projects",
    library: "Library",
    operations: "Operations",
    you: "You",
    sources: "Sources",
    deliverables: "Deliverables",
    /** The sidebar's destination for files agents made, and that page's title. */
    artifacts: "Artifacts",
    skills: "Skills",
    knowledge: "Knowledge",
    store: "Store",
    memory: "Memory",
    needsYou: "Needs You",
    agents: "Agents",
    assignments: "Assignments",
    network: "Agent Network",
    context: "Context Health",
    integrations: "Integrations",
    policies: "Action Policies",
    controls: "Agent Controls",
    alertRules: "Alert Rules",
    usage: "Usage",
    health: "Health",
    audit: "Audit",
    connections: "Connected Accounts",
    profile: "Profile",
    notifications: "Notifications",
    privacy: "Privacy",
    personalAgents: "Personal Agents",
    search: "Search",
    jump: "Jump to Project",
    appearance: "Appearance",
    /**
     * One name for each place. The sidebar, a hub's tabs, settings, search and
     * the browser tab all read these, so a place is called the same everywhere.
     */
    sessions: "Sessions",
    alerts: "Alerts",
    /** Held calls waiting for a person, across agents (Approvals.tsx). */
    approvals: "Approvals",
    automations: "Automations",
    /**
     * The one place for uploaded files, what agents deliver and knowledge
     * corpora (FilesPage.tsx). Change its name here: the sidebar, its title,
     * search and the browser tab follow.
     */
    files: "Library",
    apps: "Apps",
    plugins: "Plugins",
    /**
     * Settings' groups of what an admin sets for everyone, after `you`:
     * Workspace, then models and tools, rules and limits, and records.
     */
    workspace: "Workspace",
    modelsAndTools: "Models and tools",
    rulesAndLimits: "Rules and limits",
    records: "Records",
    /** The workspace's own section of Settings: default agents, hooks and conversation history. */
    general: "General",
    limits: "Limits",
    /** The account menu's one entry, and the page it opens. */
    settings: "Settings",
    /** On a phone, the label of the picker that lists Settings' sections. */
    section: "Section",
    newSession: "New Session",
    newAgent: "New Agent",
    shortcuts: "Keyboard Shortcuts",
  },
  attachedFilesPrompt: "Please review the attached files.",

  citation: {
    indexed: "Indexed Copy",
    live: "Live Results",
    unknown: "Source Mode Unknown",
    freshnessUnknown: "Freshness Unknown",
    lastGoodCopy: "Last Good Copy",
    copyFrom: "Copy from",
    queriedLive: "Retrieved for This Turn",
  },
  sourceOperations: {
    healthEmptyTitle: "No sources to monitor yet",
    healthEmptyHint:
      "Add a source to your Library to track freshness, sync status and dependencies.",
    addSources: "Add Sources",
    browseSources: "Browse Sources",
    healthNoMatches: "No sources match these filters.",
    selectedMissing: "The selected source is not available. Choose a source you can access.",

    contextPlacement: "Context Placement",
    attachmentHint:
      "Choose where context is included. Source read access follows its project scope; this does not change channel membership.",
    targetProject: "Target Project",
    targetChannel: "Target Channel (Optional)",
    attachProject: "Attach to Project",
    attachChannel: "Attach to Channel (Optional)",
    attach: "Attach Context",
    detach: "Detach Context",
    explicitGrants: "Explicit agent source grants remain active after detaching context.",
    noAttachments: "This source is not attached to readable project or channel context.",
    liveAttachment:
      "Attaching a live source records where it may be queried. It does not verify provider access.",
    importPlacement:
      "Import the selected copy, then attach it to the context below after the provider import succeeds.",
    health: "Context Health",
    healthHint: "Where readable sources come from, how fresh they are and who depends on them.",
    integrations: "Integrations",
    integrationsHint:
      "Connect systems, choose resources, link projects and review access, events and actions.",
    connect: "Connect",
    resources: "Resources",
    links: "Links",
    access: "Access",
    events: "Events",
    actions: "Actions",
    capabilities: "Connection Capabilities",
    subscriptions: "Event Subscriptions",
    registeredActions: "Registered Actions",
    capabilitiesHint:
      "These limits only tighten this installed connection. Agent grants, project policies and external permissions still apply.",
    noRegisteredActions: "No outbound actions are registered for this connection.",
    managedCapabilities: "The server configuration manages this connection.",
    legacyCapabilities:
      "Existing default behavior is active. Saving records an explicit allow-list; clearing all choices denies all.",
    deliverOutcomes: "Deliver Outcomes",
    saveCapabilities: "Save Connection Limits",
    direction: "Bridge Direction",
    directions: { two_way: "Two Way", inbound: "Inbound Only", outcomes: "Outcomes Only" },
    directionHint:
      "Changing a bridge requires project ownership and connection permissions. Private sources and activity never cross it.",
    saveDirection: "Save Direction",
    bindingChanged: "The channel binding changed. Reload before changing its direction.",
    eventNames: {
      app_mention: "App Mentions",
      message: "Messages",
      slash_command: "Slash Commands",
      issue_comment: "Issue Comments",
      pull_request_review_comment: "Pull Request Review Comments",
      pull_request_review: "Pull Request Reviews",
      issues: "Issues",
      pull_request: "Pull Requests",
    },
    refreshCapabilities: "Reload Connection Limits",
    bridgeSemantics:
      "Inbound Only mirrors human messages passively without waking agents or sending output. Outcomes Only ignores incoming human messages and delivers permitted outcomes and decisions.",

    inactive: "Inactive",
    linkHistory: "Link History",
    linkStates: {
      suggested: "Pending Suggestions",
      linked: "Linked History",
      ignored: "Ignored History",
    },
    refreshSuggestions: "Refresh Suggestions",
    linked: "Linked",
    ignored: "Ignored",
    noSuggestions: "No pending readable suggestions.",
    matchedRules: "Matched Rules",
    verifiedResource: "Verified Resource",
    ruleDraftHint:
      "A suggested rule is a draft. Preview it and save explicitly; linking this resource remains a separate decision.",
    saveAccess: "Save Access Mode",
    connectionType: "Connection Type",
    connectSystem: "Connect a System",
    messaging: "Slack or GitHub App",
    externalSource: "Drive or Notion Source",
    cancel: "Cancel",
    close: "Close",
    saved: "Saved",
    emptyEvents: "No readable events in the last 24 hours.",
    eventsHint:
      "Recorded events in the past 24 hours. Receipt does not prove an outbound reply was delivered.",
    connectHint:
      "Configure an installed app, or connect your own source reference. No connection is labelled live until provider work succeeds.",
    allSystems: "All Systems",
    systems: "Connected Systems",
    sources: "Context Sources",
    clients: "Messaging & GitHub Apps",
    refresh: "Refresh",
    empty: "No readable sources are configured.",
    loading: "Loading...",
    failed: "The request failed. No change was confirmed.",
    readFailed: "This integration view could not be loaded.",
    configured: "Configured, Not Verified",
    noLiveTest:
      "Configuration does not verify live delivery. A real signed event and reply are needed.",
    newSource: "Connect Source",
    name: "Source Name",
    description: "Description",
    create: "Create Source",
    provider: "System",
    origin: "Folder or Page ID",
    project: "Project",
    workspace: "Workspace",
    scopeHint:
      "The project organizes this collection. Provider searches use each reader's current upstream access.",
    choose: "Choose Resources",
    loadResources: "Load Remote Resources",
    addSelected: "Add Selected",
    noResources: "No remote resources were returned.",
    incomplete:
      "The provider returned an incomplete listing. Nothing can be imported until a complete listing is available.",
    unsupported: "Unsupported",
    selected: "Selected",
    pinned: "Choose the pages to pin. Unselected resources remain live in hybrid mode.",
    liveSelection:
      "Live search queries the configured origin with your own access. Resource selections apply only to indexed or hybrid copies.",
    selectionRequired: "Choose at least one supported resource.",
    importHint:
      "Add Selected saves this exact selection and starts a real provider import. Failed imports retain the last good copy.",
    lastGood: "Last Good Sync",
    never: "No Successful Copy",
    mode: "Access Mode",
    status: "Status",
    dependents: "Depends On It",
    snapshot: "Snapshot",
    keepSnapshot: "Keep as Snapshot",
    replace: "Replace Snapshot",
    snapshotHint:
      "A snapshot keeps the last good copy and will not sync until explicitly replaced.",
    syncSettings: "Sync Settings",
    every: "Refresh Every (Minutes)",
    stop: "Stop After Stale Hours",
    save: "Save",
    sourceDetail: "Open Source",
    noSelection: "Select a system or source.",
    importing: "Importing",
    indexing: "Indexing",
    live: "Live / In Sync",
    snapshots: "Snapshots",
    attention: "Needs Attention",
    filter: "Filter Sources",
    all: "All Sources",
    search: "Find Source",
    lifecycle: "Lifecycle",
    details: "Source Details",
    connected: "Configured",
    attempts: "Recent Attempts",
    noAttempts: "No provider attempts recorded.",
    edit: "Edit Rule",
    previewCandidate: "Unsaved Rule",
    previewBeforeSave: "Preview matching resource metadata before saving an enabled rule.",
    workspaceEvents:
      "This activity covers the whole workspace for this system. It does not identify a particular installed app.",
    ruleTitle: "Auto-link Rules",
    ruleHint:
      "Rules match existing resource attributes. Conflicting destinations always become suggestions. Matching never grants source access.",
    ruleID: "Rule ID",
    attribute: "Attribute",
    pattern: "Match Pattern",
    destination: "Destination Project",
    channel: "Destination Channel",
    ruleMode: "Link Mode",
    suggest: "Suggest",
    auto: "Auto-link by Rule",
    off: "Off",
    newRule: "New Rule",
    preview: "Preview Rules",
    previewHint: "Preview explicit metadata before enabling a rule. This never links a resource.",
    resourceID: "Resource ID",
    metadata: "Attributes (JSON)",
    invalidJSON: "Attributes must be a JSON object of string arrays.",
    noMatches: "No rules matched this resource.",
    noRules: "No readable rules.",
    rulesUnsupported: "This source provider does not support automatic project-link rules.",
    remove: "Remove",
    suggestions: "Suggested Links",
    suggestionsUnavailable: "Suggested links are not available from this server yet.",
    link: "Link",
    ignore: "Ignore",
    turnRule: "Turn Into Rule",
    noBindings: "No readable channel bindings.",
    bindings: "Slack Channel Bindings",
    routing: "Routing",
    defaultAgent: "Default Agent",
    noDefault: "No Default Agent",
    allowed: "Allowed Agents",
    enabled: "Enabled",
    disabled: "Disabled",
    eventHint:
      "Only enabled clients receive signed events. The server enforces the configured agent allow-list and channel bindings.",
    noEventEditor: "This server does not expose editable event subscriptions for this connection.",
    policy: "Workspace Action Policy",
    policyHint:
      "These are workspace restrictions. Project policy, agent policy, tool grants and external credentials can tighten them further.",
    noPolicy: "No workspace override is recorded; inherited restrictions still apply.",
    policyUnavailable: "Action policy could not be read with your permissions.",
    allow: "Allow",
    ask: "Ask",
    neverAction: "Never",
    policies: "Open Policies",
    reconnectRequired:
      "Your access needs reconnecting. Save your own credential reference, then retry.",
    healthMissing: "Sources that need reconnecting or refreshing appear here.",
  },
  sourceLifecycle: {
    heading: "Source connection",
    attention: (name: string, cause: string) =>
      `Source ${name} needs attention: ${cause}. Reconnect your own reference in Context, then retry.`,
    attemptStatus: {
      importing: "Importing",
      indexing: "Indexing",
      syncing: "Syncing",
      succeeded: "Succeeded",
      failed: "Failed",
    },
    dependents: "What relies on this source",
    agents: "Agents",
    projects: "Projects",
    noDependents: "No visible declarations or recorded uses in this window",
    conversations: "Conversations",
    untitledConversation: "Untitled Conversation",
    deliverables: "Deliverables",
    skills: "Skills",
    memory: "Memory",
    relations: {
      retrieved_in: "This conversation retrieved this source.",
      recorded_origin_run: "Recorded origin: a run that retrieved this source.",
      published_by_retrieving_run:
        "Published by a run that retrieved this source. Content dependency is not inferred.",
    },
    unsupported: {
      skills:
        "Skill-to-source relationships are not recorded; instruction text is not treated as a dependency.",
      memory:
        "Memory-to-source relationships are not recorded by this source index; note text is not treated as a dependency.",
    },
    dependencyFailed: "Source dependencies could not be loaded.",
    providers: {
      manual: "Manual",
      drive: "Google Drive",
      onedrive: "OneDrive",
      notion: "Notion",
      gcs: "Google Cloud Storage",
      s3: "Amazon S3",
    },
    grounding:
      "Local collections use their retained documents. Provider queries use the current reader’s access. Scheduled collection never grants file access, and failed reader checks never return cached external text.",
    configuration: "Configure Source",
    scopeHint:
      "The project organizes this collection. Provider queries still require each reader’s own upstream access.",
    provider: "Provider",
    origin: "Folder or page ID, or bucket URI",
    mode: "Mode",
    project: "Project (use ~ for workspace)",
    stop: "Stop after stale hours",
    owner: "Owner",
    save: "Save Configuration",
    credential: "Your credential reference",
    connect: "Save Reference",
    credentialHint:
      "Use your own allowed op:// reference. Saving a reference does not verify a connection or grant access.",
    referenceSaved: "Your reference is saved. Refresh or search to verify access.",
    sync: "Refresh Copy",
    working: "Request in progress",
    failed: "The source request failed.",
    liveUnavailable:
      "The provider could not verify your access or complete this search. No retained external text was returned.",
    retainedAccess:
      "Use Resources to browse with your own provider connection, or Try a Question to search with your current access. Retained external file listings are withheld until file access can be verified.",
    frozenAccess:
      "This collection keeps a frozen version. Its retained files cannot be listed or searched until access to that exact version can be verified. Refreshing or querying newer provider content would change the version.",
    lastGood: "Last good copy",
    noCopy: "No successful copy yet",
    manualDocuments: "Manually added documents; no external refresh",
    attempts: "Recent refresh attempts",
    emptyAttempts: "No refresh attempted",
    stopHint: "Dependent work stops after this limit. Manual sources do not expire.",
    modes: { indexed: "Collected copy", live: "Live query", hybrid: "Copy + live query" },
    status: {
      connected: "Configured, not verified",
      importing: "Importing",
      indexing: "Indexing",
      available: "Available",
      syncing: "Syncing",
      in_sync: "In sync",
      needs_attention: "Needs attention",
    },
    cause: {
      auth_expired: "Your access needs reconnecting",
      stale: "Freshness stop rule reached. Refresh or keep a snapshot.",
      quota: "Provider quota reached",
      unsupported: "Resource format or size is unsupported",
      unavailable: "Provider unavailable",
      interrupted: "Refresh interrupted. Retry to continue.",
    },
  },
  operations: {
    openAssignment: "Open Assignment",
    openHandoff: "Open Handoff",
    acknowledge: "Acknowledge",
    attention: "Agent work needs a person",
    controls: "Agent controls",
    workspaceControls: "Workspace controls",
    controlsHint:
      "Pause new work while keeping recorded work and approval rules intact. Running work reaches its recorded outcome.",
    pauseReasons: {
      workspace: "Workspace pause is in effect. Resuming this agent does not resume the workspace.",
      setup: "Complete and validate the reviewed setup before this agent can accept new work.",
      agent: "This agent is paused.",
    },
    unansweredReminder: "Remind about unanswered questions after (minutes)",
    blockedReminder: "Remind about blocked work after (minutes)",
    reminderInvalid: "Use a whole number of minutes between 0 and 10080.",
    reminderHint:
      "Use 0 to disable a reminder. Reminders update the existing item; they never approve or restart work.",
    effective: "Effective at this scope",
    scopeKinds: {
      workspace: "Workspace",
      project: "Project",
      agent: "Agent",
      personal: "Only you",
      inherited: "Inherited policy",
    },
    policyContext: "Project, agent and personal rules may narrow this further when a run starts.",
    lockedBy: "Restricted by",
    reviewDeadline: "Review Deadline",
    saveDeadline: "Save Deadline",
    reviewLatest: "Review Latest Record",
    clearDeadline: "Clear Deadline",
    expiredDeadline: "This deadline has passed. Review it before starting or resuming work.",
    lateResult: "The recorded run completed after its deadline.",
    recordedRunState: "Recorded run",
    inputs: "Inputs",
    noInputs: "No input objects were attached.",
    inputKinds: { run: "Run", artifact: "Artifact", thread: "Conversation", text: "Brief" },
    openInputRun: "Open Input Run",
    openInputConversation: "Open Input Conversation",
    openInputArtifact: "Open Input Artifact",
    artifactVersion: (n: string) => `Version ${n}`,
    unassigned: "Unassigned",
    recordedOwner: "Recorded owner",
    findPerson: (label: string) => `Find a person for ${label.toLowerCase()}`,
    ownerSelectionUnavailable:
      "The people directory is unavailable. The recorded owner will be kept.",
    paused: "Paused",
    active: "Accepting new work",
    pause: "Pause Agent",
    resume: "Resume Agent",
    pauseAll: "Pause All Agents",
    resumeAll: "Resume All Agents",
    manager: "Accountable manager",
    stopRules: "Stop rules and reminders",
    stopRulesHint: "Instructions for the agent. These do not replace the enforced action policy.",
    policies: "Action policy",
    policiesHint:
      "Control when agents may act in this context. Rules can tighten inherited limits.",
    policyScope: "Policy Scope",
    policySaved: "Policy saved.",
    policyDraft: "Unsaved changes",
    policyReset: "Discard Changes",
    defaultRule: "Default",
    categoryHints: {
      read_context: "Read available files, sources and remembered context.",
      write_files: "Create or revise files in a conversation.",
      publish_artifacts: "Make a prepared deliverable available to its audience.",
      external_messages: "Send messages through connected services.",
      call_agents: "Ask another permitted agent to do work.",
      other: "Apply the fallback rule to other permitted actions.",
    },
    category: "Action",
    rule: "Rule",
    inherited: "Inherit",
    allow: "Allow",
    ask: "Ask",
    never: "Never",
    categories: {
      read_context: "Read context",
      write_files: "Write files",
      publish_artifacts: "Publish artifacts",
      external_messages: "Send external messages",
      call_agents: "Call agents",
      other: "Other actions",
    },
    assignments: "Assignments",
    assignmentsHint:
      "Durable work with an owner, a goal and a clear definition of done. Standing assignments use the workspace scheduler.",
    newAssignment: "New Assignment",
    cancelCreate: "Cancel New Assignment",
    goal: "Goal",
    doneWhen: "Done when",
    agent: "Agent",
    project: "Project",
    owner: "Owner",
    due: "Due date",
    trigger: "When to run",
    onDemand: "On demand",
    onSchedule: "On a schedule",
    onSourceChange: "When a retained source changes",
    source: "Retained source",
    cron: "Repeat (cron)",
    create: "Create Assignment",
    run: "Run Assignment",
    cancel: "Cancel Assignment",
    watch: "Start Watching",
    accept: "Accept Assignment",
    retry: "Retry Assignment",
    openRun: "Open Recorded Run",
    doneChecks: "The answer is held to these checks",
    doneCheckKinds: {
      contains: "Contains",
      not_contains: "Does not contain",
      equals: "Is exactly",
      matches: "Matches",
    },
    continued: (n: number) => (n === 1 ? "Continued once" : `Continued ${n} times`),
    conversation: "Open Conversation",
    empty: "No assignments are visible here yet.",
    blocker: "Blocker",
    standing: "Standing assignment",
    once: "One-time assignment",
    states: {
      requested: "Requested",
      accepted: "Accepted",
      in_progress: "In progress",
      watching: "Watching",
      result: "Result recorded",
      blocked: "Blocked",
      needs_person: "Needs a person",
      cancelled: "Cancelled",
    },
    working: "Working",
    waitTime: "Waiting time",
    minutes: (n: number) => `${n} min`,
    network: "Agent network",
    networkHint:
      "Recorded handoffs between agents you can read. Every count uses the same read rules as its contracts.",
    networkEmpty: "No handoffs are recorded between visible agents yet.",
    /** The network narrowed to one agent's handoffs, and the way back to every agent's. */
    networkOf: (agent: string) => `Handoffs of ${agent}`,
    networkAll: "Show All Handoffs",
    from: "From",
    to: "To",
    volume: "Handoffs",
    waiting: "Waiting",
    blocked: "Blocked",
    contracts: "Handoff contracts",
    truncated: "Showing at most 200 visible contracts.",
    save: "Save Changes",
    saving: "Saving",
    failed: "The change could not be saved. Reload and try again.",
    loadFailed: "Agent operations could not be loaded.",
    saved: "Saved",
    loading: "Loading",
    refresh: "Refresh",
    none: "None",
    workspace: "Workspace",
  },
  activityControls: {
    filters: "Filter activity",
    all: "All",
    handoffs: "Handoffs",
    tools: "Tool Calls",
    decisions: "Decisions",
    showTools: "Show Tools",
    hideTools: "Hide Tools",
    noMatches: "No matching activity",
    noMatchesBody: "Choose another filter to see the conversation's recorded work.",
  },
  limitApproval: {
    whenReached: "When reached",
    block: "Block",
    approve: "Ask for approval",
    maxGrant: "Extra US dollars per approval",
    maxGrantPlaceholder: "For a spend limit",
    maxGrantTokens: "Max token grant",
    maxGrantTokensPlaceholder: "For a token limit",
    grantHint:
      "Set a spend or token limit and a matching cap for each approval. Leave unused pairs blank.",
    asks: "asks for approval",
    approvesUpTo: (amount: string) => `approves up to ${amount}`,
    approvesTokensUpTo: (tokens: string) => `approves up to ${tokens} tokens`,
  },
  usagePage: {
    title: "Usage",
    lede: "Agent work, human involvement and budgets, from the runs you can read.",
    range: "Time range",
    days: (n: number) => `${n} days`,
    runs: "Runs",
    alone: "Completed without help",
    needed: "Needed a person",
    unknown: "Assistance history unavailable",
    unknownNote: "Unfinished, older or recovered runs may not retain their full question history.",
    chart: "Show Chart",
    table: "Show Table",
    chartTitle: "Work by day",
    chartLabel: "Select a day to inspect its recorded work",
    stepLimited: "Stopped at the step limit",
    other: "Other work",
    otherNote:
      "Other work includes in-flight, failed or stopped runs without a recorded question, and runs with unavailable assistance history.",
    timezone: "Days are shown in UTC.",
    day: "Day",
    details: "Selected day",
    clearDay: "Show Entire Range",
    agents: "By agent",
    origin: "By origin",
    avg: "Average duration",
    handoffs: "Handoffs out",
    failed: "Failed",
    lastFailure: "Latest failure",
    noFailure: "None recorded",
    openFailure: "Open Failed Run",
    cost: "Spend",
    tokens: "Tokens",
    noData: "No runs in this interval",
    noDataBody: "Recorded work will appear here when agents run.",
    loadFailed: "Usage could not be loaded.",
    dayFailed: "The selected day's breakdown could not be loaded.",
    retry: "Try Again",
    priced: "Priced in US dollars",
    partialCost: "Spend excludes unpriced calls and other currencies.",
    run: "Open Run",
    ended: "Of ended runs, including waiting time",
    dayLabel: (day: string, runs: number, alone: number, needed: number) =>
      `${day}: ${runs} ${runs === 1 ? "run" : "runs"}, ${alone} completed without help, ${needed} needed a person`,
  },
  /** The product, as a sender: what every system message is shown from, whatever name its record keeps. */
  product: "Humagen",
  /** A private side thread: one person's own conversation with one agent, opened from a shared one. */
  sideThread: {
    open: "Side Thread",
    title: "Side Thread",
    hint: "Only you and the agent read it. It starts with this conversation so far. Nothing of it shows here unless you post it back.",
    agent: "Agent",
    message: "Message",
    start: "Start Side Thread",
    failed: "The side thread could not be opened.",
    /** Heading a side thread: whose it is, and the way back to where it came from. */
    only: "Side thread, only you",
    from: "Open Conversation",
    /** Under that heading: what the side thread started with. */
    seeded: "The conversation as it stood when you opened this. Replies continue here.",
    /** When the oldest turns of a long conversation did not fit. */
    cut: (n: number) => `Its oldest ${n === 1 ? "turn was" : `${n} turns were`} left out to fit.`,
    postBack: "Post to Conversation",
    postHint:
      "Write a summary for everyone in the original conversation. Omit private details and credentials. Only this text will be posted.",
  },
  forking: {
    fromHere: "Fork",
    /** Replay with another agent (DES-058): the same prompt, in a fork at that turn. */
    replay: "Replay With",
    replayWith: (agent: string) => `Replay with @${agent}`,
    replayHint: "Sends the same prompt to the agent you pick, in a new branch from this turn.",
    replayFailed: "Could not replay. Try again.",
    archive: "Read-only conversation archive",
    title: "Fork Conversation",
    create: "Create Fork",
    name: "Fork title",
    agents: "Agents for future messages",
    sources: "Sources for future turns",
    inherit: "Inherit available sources",
    none: "No Sources",
    selected: "Choose Sources",
    sourceHint:
      "Only selected sources are available in future turns, including sources configured on agents.",
    hint: "History through this turn becomes read-only context. The new conversation is private in the same project. Source access remains required.",
    failed: "The fork could not be created.",
    loading: "Loading choices…",
    context: "Read-only fork context",
    parent: "Open Source Conversation",
    through: "Forked through",
    empty: "No agents selected. Choose agents or tag one in your next message.",
    bringBack: "Bring Back Result",
    result: "Result to post",
    bringHint:
      "Post this result as your own message in the source conversation. This does not execute tags, tools or pending actions.",
    brought: "Result posted to the source conversation.",
    bringFailed: "The result could not be posted.",
    cancel: "Cancel",
    join: "Each Decides",
    all: "All Selected Agents",
    mode: "Who answers",
  },
  /**
   * Continuing a conversation imported from another tool: the action on a
   * document's row, its failures, and what the new conversation says of its
   * origin. A tool is named as its import names it ("imported from TOOL").
   */
  continueImport: {
    action: "Continue Conversation",
    /** The row for one project, when the source is filed in more than one. */
    actionIn: (project: string) => `Continue in ${project}`,
    /** The workspace itself, as a place to continue in. */
    workspace: "Workspace",
    menu: (title: string) => `Actions for ${title}`,
    starting: (title: string) => `Starting a conversation from ${title}…`,
    reload: "Reload Documents",
    forbidden: "You are not allowed to start a conversation from this document.",
    gone: "This document or its source is no longer here, or you can no longer see it.",
    tooLarge: "This conversation is too large to continue.",
    failed: "The conversation could not be started.",
    tools: {
      claude: "Claude Code",
      codex: "Codex",
      chatgpt: "ChatGPT",
      "claude-ai": "claude.ai",
    },
    heading: (tool: string) => `Imported from ${tool}`,
    headingUnknown: "Imported document",
    speakers: {
      user: "User",
      assistant: "Assistant",
      tool: "Tool call",
      result: "Tool result",
      document: "Document",
    },
    /** How a turn is named: its speaker there, and the tool it is from. */
    speaker: (speaker: string, tool: string) => `${speaker}, imported from ${tool}`,
    turnCut: "Shortened",
    facts: "What was carried over",
    sent: (sent: number, kept: number) =>
      `${sent} of ${kept} ${kept === 1 ? "turn" : "turns"} sent`,
    mainPath: "Main path",
    oneBlock: "Sent as one block",
    speakersUnknown: "Speakers not known",
    shortened: (n: number) => `${n} shortened to fit`,
    branches: (n: number) => `${n} ${n === 1 ? "branch" : "branches"} not continued`,
    noBranches: "No other branches",
    files: (n: number) => `Files on ${n} ${n === 1 ? "turn" : "turns"} not imported`,
    importLeftOut: (n: number) => `Import left out ${n} ${n === 1 ? "turn" : "turns"}`,
    importShortened: (n: number) => `Import shortened ${n} ${n === 1 ? "turn" : "turns"}`,
    importUnknown: "What the import left out is not known",
    started: "Started",
    ended: "Last turn",
    revision: (short: string) => `Revision ${short}`,
    changedSince: "The document has changed in its source since this conversation was started.",
    goneSince: "The document is no longer in its source.",
  },
  conversationAccess: {
    title: "People & Access",
    add: "Invite",
    handle: "Add people",
    search: "Search by name or @handle",
    /** No one in the directory matches; Invite still adds the handle as typed. */
    noMatch: "No one in the workspace matches. Invite adds this handle.",
    added: "Added",
    people: "People",
    /** The list's heading, with how many people are in. */
    inHere: (n: number) => `In this conversation · ${n}`,
    /** Under the people: where a conversation's agents come from. */
    agentsNote: "Agents are not invited: the ones its project turns on can answer here.",
    remove: "Remove",
    removeOne: (name: string) => `Remove ${name}`,
    owner: "Owner",
    you: "(you)",
    failed: "Access could not be changed.",
    updated: "Access updated.",
    makePrivate: "Make Private",
    privateHint:
      "Only participants and authorized workspace administrators can read this conversation.",
    sharedHint:
      "Anyone who can read this project can read this conversation. Removing a participant does not remove their project access.",
    forkHint: "Readers also need access to every source conversation in this fork's lineage.",
  },
  projectRollup: {
    title: "Initiative Overview",
    children: "Child Projects",
    notes: "Decisions & Risks",
    needs: "Needs Your Attention",
    inherited:
      "Policies, shared context, skills and approved memory flow down. Child decisions and risks stay in their original projects.",
    emptyProjects: "No readable child projects yet.",
    emptyNotes: "No confirmed decisions or risks.",
    emptyNeeds: "Nothing needs your attention.",
    loading: "Loading project rollup...",
    failed: "Project rollup could not be loaded.",
    more: "More readable items are available in their original project views.",
    active: "Active",
    conversations: "Conversations",
    unread: "Unread",
    attention: "Needs Attention",
    runs: "Runs in 30 Days",
    decision: "Decision",
    risk: "Risk",
    review: "Review",
    open: "Open Project",
    manage: "Manage",
    context: "Shared Context",
    policies: "Policies",
  },
  projectTemplates: {
    parentMismatch: "This template does not fit the selected project type or parent.",
    start: "Start From",
    blank: "Blank Project",
    initiative: "Initiative",
    underInitiative: "Under Initiative",
    hint: "Templates create channel and skill configuration together. Memory, credentials and integrations are never included.",
    failed: "Templates could not be loaded.",
  },
  projectFork: {
    archive: "Copy Conversations as Read-only Archive",
    archiveHint:
      "Copy saved text only, with source access still required. Archives cannot send messages or run agents.",
    origin: "Forked from",
    originHidden: "Forked project",
    title: "Fork Project",
    name: "New project name",
    titleField: "Project title",
    parent: "Parent project",
    company: "Workspace",
    create: "Create Fork",
    retry: "Retry Copy",
    memory: "Confirmed memory to copy",
    sources: "Sources to link",
    noMemory: "No confirmed memory is available.",
    hint: "Copy project structure, agent configuration and skills. Conversations, schedules and approvals stay in the source. The new project is private; integration rules are copied disabled and live bindings are detached.",
    hidden: "The copy stays hidden and cannot run until every step is ready.",
    failed: "The project could not be copied.",
    cancel: "Cancel",
    loading: "Loading confirmed context…",
    status: "Copy status",
    preparing: "Preparing",
    stopped: "Stopped Before Publication",
    ready: "Ready",
    result: (projects: number, agents: number, memory: number) =>
      `${projects} projects, ${agents} agents and ${memory} confirmed memories`,
  },
  /** The list of keys that ? opens (ShortcutHelp.tsx). Every key in it is one the console handles (shortcuts.ts). */
  keyboardShortcuts: {
    title: "Keyboard shortcuts",
    close: "Close keyboard shortcuts",
    scopes: {
      anywhere: "Anywhere",
      search: "In search",
      composer: "In the composer",
      editor: "In a file editor",
    },
    labels: {
      search: "Search",
      shortcuts: "Show keyboard shortcuts",
      move: "Move through results",
      open: "Open the result",
      dismiss: "Close",
      send: "Send",
      newLine: "Add a line",
      sendNow: "Send now, stopping what runs",
      plus: "Open the + menu",
      save: "Save the file",
      find: "Find in the file",
    },
    /** A key as it is printed, the Mac's sign on a Mac and its name elsewhere. */
    keys: {
      mod: (mac: boolean) => (mac ? "⌘" : "Ctrl"),
      shift: (mac: boolean) => (mac ? "⇧" : "Shift"),
      enter: (mac: boolean) => (mac ? "↵" : "Enter"),
      escape: "Esc",
      up: "↑",
      down: "↓",
    },
  },
  projectSwitcher: {
    title: "Search Workspace",
    search: "Search your workspace",
    hint: "Search pages, actions, sessions, messages, projects, agents, files and sources",
    kinds: "Search in",
    all: "All",
    projects: "Projects",
    agents: "Agents",
    /** Sessions, by the name the sidebar gives them. */
    conversations: "Sessions",
    messages: "Messages",
    /** The places the person may open, found by their names. */
    goTo: "Go to",
    /** What the person may do from search, each with its keys when it has some. */
    actions: "Actions",
    files: "Files",
    sources: "Sources",
    results: "Search results",
    recent: "Browse workspace",
    resultCount: (count: number) => `${count} ${count === 1 ? "result" : "results"}`,
    keyboard: "Navigate results",
    bounds: "Messages and answers from the past year",
    openResult: "Open",
    close: "Close search",
    empty: "No results found. Try another word or search in All.",
    failed: "Search could not be loaded.",
    loading: "Searching…",
    open: "Switch Project",
  },
  conversation: {
    overview: "Overview",
    /** The project a session is filed in, opened from its header; on a phone, from its menu. */
    openProject: "Open Project",
    activeRuns: {
      label: "Active runs",
      decisions: "Needs your input",
      writeFile: "Write this file?",
      status: {
        approval: "Needs approval",
        input: "Needs input",
        working: "Working",
        queued: "Queued",
        waiting: "Waiting",
      },
    },
    askedAgents: (names: string[]) => `Asked ${names.join(", ")}`,
    overviewSections: {
      environment: "Environment",
      context: "Context",
      agents: "Agents",
      changes: "Changes",
      connected: "Connected",
      disconnected: "Not connected",
      noRepos: "No repositories yet",
      noContext: "Context usage not reported yet",
      noAgents: "No agents yet",
      noChanges: "No changes yet",
      noPulls: "No pull requests yet",
      unknownCounts: "Line counts not reported",
      partial:
        "Showing available evidence. More files or runs may be available in Workspace and Activity.",
      partialCounts: "Totals cover files with reported line counts.",
      sandbox: "sandbox available",
      failed: "Could not load the conversation overview.",
      retry: "Retry",
      status: { working: "working", done: "done", failed: "failed", waiting: "waiting" },
      pullStatus: { open: "Open", merged: "Merged", closed: "Closed" },
    },
    artifactEditCopy: "Edit a Copy",
    artifactCopyBusy: "Creating Copy...",
    artifactCopyFailed: "Could not create an editable copy.",
    artifactCreatedBy: "Created by",
    contextSections: "Context Sections",
    sourcesTab: "Sources",
    instructionsTab: "Instructions",
    settings: "Conversation Settings",
    messageActions: "Message actions",
    copyMessage: "Copy message",
    copyAnswer: "Copy answer",
    outcomeKind: { recommendation: "Recommendation", decision: "Decision", update: "Result" },
    outcomeDecisions: "Decisions",
    outcomeNext: "Next Action",
    redirect: "Redirect",
    redirectPrompt: (agent: string, link: string) =>
      `@${agent} redirecting [this outcome](${link}). Please change direction: `,
    stopAgent: (agent: string) => `Stop ${agent}`,
    delegatedWork: (count: number, working: boolean) =>
      `${count} ${count === 1 ? "agent" : "agents"} ${working ? "started working" : "worked"}`,
    stoppingAgent: (agent: string) => `Stopping ${agent}`,
    openCall: (agent: string) => `Open ${agent}'s conversation`,
    callAsked: (caller: string) => `${caller} asked`,
    callStatus: {
      in_progress: "Working",
      waiting: "Waiting for you",
      error: "Failed",
      denied: "Not allowed",
    } as Partial<
      Record<"pending" | "in_progress" | "waiting" | "complete" | "denied" | "error", string>
    >,
    activityAgents: "All runs",
    activityCalls: (count: number) => `${count} calls`,
    activityYouAsked: "You asked",
    activityEmpty: "Nothing has run yet",
    activityEmptyBody:
      "Every agent run in this conversation is listed here, oldest first, and opens to what it was asked and answered.",
    copyConversation: "Copy Conversation",
    copied: "Copied",
    stopTurn: "Stop Turn",
    stoppingTurn: "Stopping…",
    stopPending: "Stop requested. Waiting for the recorded turn to end.",
    stopDelayed: "The turn has not ended yet. Check its activity or try Stop Turn again.",
    activity: "Activity",
    context: "Context",
    people: "People & Access",
    deliverables: "Deliverables",
    skills: "Skills",
    memory: "Memory",
    project: "Project",
    projectAction: "Project and sharing",
    private: "Private",
    shared: "Project conversation",
    agents: (count: number) => `${count} ${count === 1 ? "agent" : "agents"} took part`,
    agentsInvolved: (names: string[]) => `Agents involved: ${names.join(", ")}`,
    agentsMore: (count: number) => `+${count}`,
    sourcesFailed: "Project context could not be loaded.",
    sourcesEmpty: "No sources are attached to this project yet.",
    sourceMode: "Indexed",
    sourceUpdates: "Imported documents",
    sourceOrigin: "Origin",
    sourceImported: "Imported",
    sourceHealth: "Available for search",
    sourceEmpty: "No text has been indexed",
    sourcePassages: (count: number) => `${count} ${count === 1 ? "passage" : "passages"} indexed`,
    sourceExcluded: "Excluded from search",
    more: "Show More",
    artifactUse: "Use This Result",
    artifactAccept:
      "I reviewed the whole file, including notes and sources, for this project's audience",
    artifactAddKnowledge: "Add to Knowledge",
    artifactSuggestMemory: "Suggest Memory",
    artifactSource: "Knowledge Source",
    artifactChooseSource: "Choose a Source",
    artifactNoSource:
      "Add a manual indexed knowledge source in this project to retain accepted results.",
    artifactOpenContext: "Open Project Context",
    artifactPromotionFailed:
      "The accepted result could not be retained. Your selection is kept so you can try again.",
    artifactPromoted: "This exact version was added to the selected knowledge source.",
    artifactMemoryPending: "Memory proposed. A project owner must review it before it is used.",
    artifactSharedRequired:
      "Publish a reviewed shared result before adding it to project knowledge or memory.",
    artifactPromotionSaving: "Saving…",
    artifactSourcesLoading: "Loading knowledge sources…",
    artifactSourceRetry: "Try Again",
    artifactSourceFailed: "Knowledge sources could not be loaded.",
    artifactPresentation: (name: string) => `Presentation: ${name}`,
    artifactPDF: "Download PDF",
    artifactPDFBusy: "Preparing PDF…",
    artifactPDFFailed:
      "The PDF could not be prepared. Download the original to retain the full content.",
    artifactReadSource: (id: string, version: number) =>
      ` Read the immutable source with file_read path artifact:${id}@${version}.`,
    artifactNoMatch: "No deliverables match this type.",
    sourceDocs: (count: number) => `${count} ${count === 1 ? "document" : "documents"}`,
    peopleEmpty: "No participants are recorded yet.",
    contextHint:
      "Sources available to this project. Expand a source to see its documents, origins and import times.",
    tools: (count: number) => `${count} ${count === 1 ? "work step" : "work steps"}`,
    complete: (count: number) => `${count} completed`,
    blocked: (count: number) => `${count} need attention`,
    /** What a kind of step did, in the past and while it runs. */
    stepWords: {
      search: {
        done: "searched the web",
        live: "searching the web",
        one: (t: string) => `searched the web for ${t}`,
      },
      read: { done: "read files", live: "reading files", one: (t: string) => `read ${t}` },
      fetch: {
        done: "fetched a page",
        live: "fetching a page",
        one: (t: string) => `fetched ${t}`,
      },
      memory: {
        done: "checked memory",
        live: "checking memory",
        one: (t: string) => `checked memory for ${t}`,
      },
      run: { done: "ran a command", live: "running a command", one: (t: string) => `ran ${t}` },
      write: { done: "made changes", live: "making changes", one: (t: string) => `changed ${t}` },
      tool: { done: "used a tool", live: "using a tool", one: (t: string) => `used ${t}` },
    },
    stepNeedsYou: "waiting for you",
    openProfile: "Open its profile to see how it is set up",
    stepFailed: (count: number) => `${count} failed`,
    /** Under a long ask one agent gave another: show all of it, or its first lines again. */
    askMore: "Show all",
    askLess: "Show less",
    /**
     * A run of tool calls between two parts of an answer, as one line, and
     * each call in it as a row. `one` names what a lone call was pointed at;
     * `many` counts calls of one kind.
     */
    toolLine: {
      read: {
        one: (t: string) => `Read ${t}`,
        a: "Read a file",
        many: (n: number) => `Read ${n} files`,
      },
      lookup: {
        one: (t: string) => `Checked ${t}`,
        a: "Checked a source",
        many: (n: number) => `Checked ${n} sources`,
      },
      search: {
        one: (t: string) => `Searched ${t}`,
        a: "Ran a search",
        many: (n: number) => `Ran ${n} searches`,
      },
      fetch: {
        one: (t: string) => `Fetched ${t}`,
        a: "Fetched a page",
        many: (n: number) => `Fetched ${n} pages`,
      },
      memory: {
        one: (t: string) => `Checked memory for ${t}`,
        a: "Checked memory",
        many: (n: number) => `Checked memory ${n} times`,
      },
      run: {
        one: (t: string) => `Ran ${t}`,
        a: "Ran a command",
        many: (n: number) => `Ran ${n} commands`,
      },
      write: {
        one: (t: string) => `Changed ${t}`,
        a: "Made a change",
        many: (n: number) => `Made ${n} changes`,
      },
      tool: {
        one: (t: string) => `Used ${t}`,
        a: "Used a tool",
        many: (n: number) => `Used ${n} tools`,
      },
      created: (path: string) => `Created ${path}`,
      updated: (path: string) => `Updated ${path}`,
      wrote: (path: string) => `Wrote ${path}`,
      files: (n: number) => `Updated ${n} files`,
      running: (what: string) => `Running ${what}`,
      /** A call the model is still writing, with how much of it there is so far. */
      writing: (what: string, size: string) => `Running ${what}, ${size} written`,
      failed: (n: number) => `${n} failed`,
      /** Calls that failed and that a later call in the turn recovered: said quietly, not as a failure. */
      retried: (n: number) => `${n} retried`,
      /** A row for a failed call that a later call recovered. */
      retriedRow: "retried",
      /**
       * Beside a call a try or turn that ended left unfinished, in its row or
       * beside the line that names it alone by what it was: it is not
       * running, and has no result.
       */
      unfinished: "no result",
      /** Calls a try or turn that ended left unfinished, beside the line that names the rest. */
      unfinishedCount: (n: number) => `${n} with no result`,
      /** Every call in the run failed, so there is nothing done to name. */
      allFailed: (n: number) => `${n} steps failed`,
      /** Every call of a try or turn that ended was left unfinished, so there is nothing done to name. */
      allUnfinished: (n: number) => `${n} steps with no result`,
      earlierFailed: (n: number) =>
        `${n} earlier failed ${n === 1 ? "command" : "commands"} not shown`,
      waiting: "waiting for you",
      /** A call waiting on a person, when it has no title of its own. */
      waitingCall: "A tool call",
      showMore: "Show more",
      showLess: "Show less",
      arguments: "Arguments",
      result: "Result",
      /** What a step or a call to another agent says when it has none: a call an ended turn left unfinished, on its own row or Slack card. */
      noResult: "No result",
      openFile: (path: string) => `Open ${path} in the Workspace`,
      details: (what: string) => `Details of ${what}`,
      /** The failed count, as a button that opens the run of steps at its failures. */
      showFailed: (n: number) => `${n} failed, show ${n === 1 ? "it" : "them"}`,
      showDetails: "Show details",
      hideDetails: "Hide details",
      input: "Input",
      copyCommand: "Copy command",
      /** How long a step has run so far, for a reader of the screen. */
      elapsed: (time: string) => `Running for ${time}`,
    },
    /** A delegated run that failed: why, the way to its run, and Retry. */
    callFailure: {
      details: "Show details",
      retry: "Retry",
      retrying: "Retrying",
      /** Posted: the agent was asked again, in the conversation's next message. */
      retried: "Asked again",
      retryFailed: "Could not ask again. Try once more.",
    },
    /** A connection a run needed that the person has not made. */
    connect: {
      title: (name: string) => `${name} is not connected`,
      body: (name: string) =>
        `The agent needed your ${name} account and could not use it. Connect it, then ask again.`,
      action: (name: string) => `Connect ${name}`,
    },
    /** A GitHub reference in an answer, as a chip. */
    githubRef: {
      pull: (ref: string) => `Pull request ${ref}`,
      issue: (ref: string) => `Issue ${ref}`,
      commit: (ref: string) => `Commit ${ref}`,
      ref: (ref: string) => `GitHub ${ref}`,
    },
    /** The files a finished turn changed, as one card under it. */
    changes: {
      title: (n: number) => `${n} ${n === 1 ? "file" : "files"} changed`,
      review: "Review",
      reviewLabel: (n: number) =>
        `Review the ${n === 1 ? "change" : `${n} changed files`} in the Workspace`,
      show: "Show changed files",
      hide: "Hide changed files",
      /** Files a summary with a cap leaves out, as its last line. */
      more: (n: number) => `and ${n} more`,
    },
    askAgent: (agent: string) => `Ask ${agent}`,
    question: "Clarification",
    answerChoice: "Send Answer",
    replyPlaceholder: "Type a reply or @mention an agent",
    questionHint: "This answers the question. Approvals for actions remain separate.",
    decisionCard: {
      approval: "Approval requested",
      question: "Question for you",
      details: "View proposed action",
      file: "File",
      contents: "Proposed contents",
    },
    artifactFailed: "The artifact could not be loaded.",
    artifactEmpty: "No deliverables have been saved in this conversation yet.",
    artifactFeedback: "Request Changes",
    artifactPreview: "Preview",
    artifactVersions: "Versions",
    artifactSources: "Provenance",
    artifactDraft: "Saved artifact",
    artifactHint:
      "Review and download this version, or ask its agent for a revision in the conversation.",
  },
  agentLook: {
    tab: "Appearance",
    name: "Display name",
    nameHint: "What people call it in the console and in Slack. People still tag it by its handle.",
    greeting: "Greeting",
    greetingHint:
      "A sentence or two in its voice, shown where people meet it, such as the Slack app's Home.",
    starters: "Starters",
    startersHint: (max: number) =>
      `Messages people send it in one click, on its home and in Slack. Up to ${max}.`,
    starter: (n: number) => `Starter ${n}`,
    starterPlaceholder: "The message it sends, such as: Summarize the latest reports.",
    noStarters: "No starters yet.",
    addStarter: "Add Starter",
    moveUp: (n: number) => `Move starter ${n} up`,
    moveDown: (n: number) => `Move starter ${n} down`,
    removeStarter: (n: number) => `Remove starter ${n}`,
    saveStarters: "Save Starters",
    startersSaved: "Starters saved",
    startersFailed: "The starters could not be saved.",
    character: "Character",
    characterHint: "The bot people see beside its name.",
    colorHint: "Its mark and its Slack picture use this color.",
    /** Each mascot an agent may be drawn as. */
    characters: {
      detective: "Detective",
      writer: "Writer",
      engineer: "Engineer",
      scientist: "Scientist",
      inspector: "Inspector",
      spy: "Secret agent",
      plain: "Plain",
    },
    shape: "Shape",
    color: "Color",
    colorTaken: "Another agent has this color",
    face: "Face",
    faces: { eyes: "Eyes", mouth: "Eyes and mouth" },
    finish: "Finish",
    finishes: { fabric: "Fabric", plastic: "Plastic", smooth: "Smooth", flat: "Flat" },
    hat: "Hat",
    hats: { none: "None", beret: "Beret", beanie: "Beanie", party: "Party", crown: "Crown" },
    glasses: "Glasses",
    glassesKinds: { none: "None", round: "Round", square: "Square", shades: "Shades" },
    headphones: "Headphones",
    bowTie: "Bow tie",
    shuffle: "Shuffle",
    reset: "Use Default Appearance",
    discard: "Discard",
    save: "Save Appearance",
    saved: "Appearance saved",
    defaultBadge: "Default",
    readOnly: "Only the agent's owners can change how it looks.",
    nameTaken: "Another agent is called that. Pick another name.",
    colorTakenNow: "Another agent took that color. Pick another.",
    failed: "The appearance could not be saved.",
    atCreate: "How it looks",
    notKeptAtCreate: "The agent was made, but its appearance was not kept. Set it on its Profile.",
  },
  agentHome: {
    tab: "Home",
    ask: (name: string) => `Ask ${name}`,
    askPlaceholder: (name: string) => `Ask ${name} to…`,
    hello: (name: string) => `Hi, I'm ${name}.`,
    editLook: "Edit Appearance",
    settings: "Settings",
    putToWork: (name: string) => `Put ${name} to work`,
    noGreeting: "Nobody has written what this agent says about itself yet.",
    noStarters: "It offers no starters yet.",
    noStartersOwner: "It offers no starters yet. Add them in its settings, under Starters.",
    addStarters: "Add Starters",
    paused: (name: string) => `${name} is paused and answers nobody until it is resumed.`,
    startFailed: "The session could not be started. Try again.",
    startRefused: (why: string) => `The session was not started: ${why}`,
    lastDay: (runs: number, failed: number) =>
      `${runs} run${runs === 1 ? "" : "s"} in the last day${failed > 0 ? `, ${failed} failed` : ""}`,
  },
  agentCreate: {
    title: "New Agent",
    artTitle: "Your own agent",
    artLine: "Give it a goal, a name and a look. People ask it in sessions and in Slack.",
    goal: "What's it for?",
    goalHint: "Pick the outcome you want. You can change everything after.",
    search: "Search templates",
    templates: "Templates",
    noMatch: (q: string) => `No template matches "${q}".`,
    describe: (builder: string) => `Describe It to ${builder}`,
    continue: "Continue",
    customize: "Make it yours",
    customizeHint:
      "Its instructions, tools and starters come from the template. Change any of them later in its settings.",
    name: "Name",
    handle: (handle: string) => `People tag it as @${handle}.`,
    nameNeeded: "Give it a name with at least one letter or digit.",
    startsOn: (provider: string, model: string) => `It starts on ${provider} / ${model}.`,
    noModel: "No model is set up yet. Ask an administrator to add a model provider first.",
    back: "Back",
    create: "Create Agent",
    creating: "Creating…",
    failed: "The agent could not be created.",
    taken: "An agent or a person already has that name. Try another.",
    retired: "An agent with that name was retired, and its name stays taken. Try another.",
    lookNotKept: (name: string) =>
      `${name} was made, but its look, greeting and starters were not saved. Try again, or open its settings and set them there.`,
    retryLook: "Save Appearance Again",
    openWithoutLook: "Open Without Appearance",
    templatesFailed: "The templates could not be read.",
    unknownTemplate: "That template is not offered any more. Pick another.",
    retry: "Retry",
  },
  agentSettings: {
    nav: "Agent settings",
    section: "Section",
    groups: {
      overview: "Overview",
      identity: "Identity",
      behavior: "Behavior",
      capabilities: "Capabilities",
      access: "Access",
      quality: "Quality",
    },
    sections: {
      overview: "Overview",
      general: "Profile",
      /** The old Appearance address, which opens Profile. */
      look: "Profile",
      prompt: "Instructions",
      starters: "Starters",
      model: "Model",
      memory: "Memory",
      review: "GitHub",
      skills: "Skills",
      context: "Knowledge",
      access: "Sharing",
      calls: "Calls",
      queue: "Approvals",
      integrations: "Integrations",
      slack: "Slack",
      evals: "Evals",
      alerts: "Alert Rules",
      revisions: "Revisions",
    },
    /** Who answers a message that names no agent, and how it is picked: on Profile. */
    picked: "How it is picked",
    /** Change an agent by describing the change to the builder, the entry agent, in a session. */
    editWith: (builder: string) => `Edit with ${builder}`,
    opening: (builder: string) => `Opening ${builder}…`,
    editTitle: (name: string) => `Edit ${name}`,
    editLede: (builder: string) =>
      `Describe the change to ${builder} in a session. Review the proposed prompt, tools, connections and eval results before you approve it.`,
    editFailed: (builder: string) => `The session with ${builder} could not be opened.`,
    /** Profile's sections: its name, how it is picked, and whether it answers. */
    nameSection: "Name",
    status: "Status",
    home: "Home",
    settings: "Settings",
    rename: "Rename",
    renameLabel: "Display name",
    save: "Save",
    cancel: "Cancel",
    renameFailed: "The name could not be saved.",
    completed: (n: number) => `${n} run${n === 1 ? "" : "s"} completed this week`,
    noneCompleted: "No runs completed this week",
    statsFailed: "Its runs could not be counted.",
    slack: "Slack",
    slackOwn: (client: string) => `Answers as ${client}`,
    slackShared: "Answers through the workspace's Slack app",
    setUp: "Set Up",
    manage: "Manage",
    instructions: "Instructions",
    instructionsLine: (lines: number, chars: number) =>
      `${lines} line${lines === 1 ? "" : "s"}, ${chars.toLocaleString()} characters`,
    edit: "Edit",
    stop: "Stop or remove",
    pause: "Pause",
    pauseWhat: (name: string) =>
      `Stop ${name} from answering. Its sessions stay, and you can resume it later.`,
    resume: "Resume",
    resumeWhat: (name: string) =>
      `${name} is paused and answers nobody. Resume it to let it answer.`,
    retire: "Retire",
    retireWhat: (name: string) =>
      `Remove ${name} from the workspace for good. Its sessions and revisions stay readable, its schedules are paused, and its name stays taken.`,
    retireConfirm: (name: string) => `Retire ${name}?`,
    retireConfirmWhat:
      "It stops answering at once and leaves every list, and no new agent can take its name. Pausing keeps it instead.",
    keep: "Keep It",
    kept: "The platform writes this agent again, so it can be paused, not retired.",
    controlFailed: "Its state could not be changed. Try again.",
    controlUnread: (name: string) =>
      `Whether ${name} is paused could not be read, so it cannot be paused or resumed yet.`,
    readOnly: "Only the agent's owners can change these.",
  },
  agentSlackApp: {
    title: "Its own Slack app",
    connected: "Connected",
    notConnected: "Not connected",
    what: "Give this agent a Slack app of its own, so people can mention it and message it by name. The workspace's Slack app keeps answering for every agent.",
    connectedAs: (client: string) =>
      `Connected as ${client}. Mentioning it in any of the workspace's Slack apps asks this agent, and its own app answers.`,
    step1: "Create the app in Slack. Its manifest is made from this agent's look.",
    create: "Create in Slack",
    step2: "Install it to your workspace, and upload this agent's picture as its icon.",
    step3: "Paste its bot token and signing secret. Slack says which app and bot they are.",
    token: "Bot token",
    signing: "Signing secret",
    connect: "Connect",
    askAdmin: "Ask a workspace admin to connect one.",
    failed: "The Slack app could not be read or connected.",
  },
  clientConnect: {
    heading: "Connect a system",
    open: "Connect a System",
    intro:
      "Install your Slack app or GitHub App first, then provide its credentials here. Saving configures the connection; a real reply verifies it works.",
    invalidDefaultAgent:
      "The default must name one agent. Use letters, digits, underscores or dashes, starting with a letter or digit.",
    invalidAgents:
      "List individual agent names, separated by commas. This form does not grant access to every agent.",
    invalidGithubLogin:
      "Give the GitHub App's own login, such as your-app[bot], so mentioning it can reach the default agent.",
    credentialsRequired: "Give both a token and a signing secret.",
    failed: "The connection could not be created. Try again.",
    system: "System",
    slack: "Slack",
    github: "GitHub",
    id: "Connection ID",
    idHint: "A unique name of up to 40 lowercase letters, digits and dashes.",
    name: "Name",
    slackTeam: "Slack team ID",
    slackTeamPlaceholder: "T0123ABC",
    githubAccounts: "GitHub accounts",
    githubAccountsHint: "Account or organization names, separated by commas.",
    installation: "Installation ID (optional)",
    botLogin: "GitHub bot login",
    botLoginHint:
      "The app's own GitHub login, such as your-app[bot]. Required with a default agent so native @mentions can reach it.",
    botLoginPlaceholder: "your-app[bot]",
    app: "App ID (optional)",
    defaultAgent: "Default agent (optional)",
    defaultAgentHint:
      "Answers messages that name no agent. With no default and no allowed agents, nothing can run.",
    allowedAgents: "Other allowed agents (optional)",
    allowedAgentsHint:
      "Individual agent names, separated by commas. No access is granted by default.",
    credentialHint:
      "Credential values are stored by the server and never shown again. An environment reference must be permitted by your workspace operator. For GitHub, give an installation token, or the GitHub App's private key with its App ID and Installation ID so the server mints and refreshes installation tokens.",
    people: "People mapping (optional)",
    peopleHint: (surface: "slack" | "github") =>
      surface === "slack"
        ? "Map Slack member IDs to Humagen subjects, such as U0123ABCDEF=alice, one per line or separated by commas."
        : "Map GitHub logins to Humagen subjects, such as octocat=alice, one per line or separated by commas.",
    peoplePlaceholder: (surface: "slack" | "github") =>
      surface === "slack" ? "U0123ABCDEF=alice" : "octocat=alice",
    peopleLabel: "People",
    peopleMapped: (count: number) => `${count} mapped`,
    tokenSource: "Token source",
    signingSource: "Signing secret source",
    value: "Value",
    reference: "Environment reference",
    token: "Token",
    tokenReference: "Token reference",
    tokenPlaceholder: "env:HUMAGEN_SLACK_TOKEN",
    signing: "Signing secret",
    signingReference: "Signing secret reference",
    signingPlaceholder: "env:HUMAGEN_SLACK_SIGNING_SECRET",
    connecting: "Connecting…",
    connect: "Connect",
    emptyAdmin:
      "Connect an installed Slack app or GitHub installation. Its secrets are written once and never shown again.",
    emptyReader: "An administrator can connect a Slack app or GitHub installation.",
    webhook: (surface: "slack" | "github") =>
      `Your app must send signed events to the server's integration listener at /connectors/${surface}. Your workspace operator provides its public address.`,
  },
  notifications: {
    title: "Notifications",
    pageDescription: "Updates and requests in one place. Open a notification to read or respond.",
    deliveries: "Delivered updates",
    emptyHint: "New updates appear here according to your notification preferences.",
    retry: "Try Again",
    count: (count: number) =>
      `Notifications, ${count} ${count === 1 ? "notification" : "notifications"}`,
    empty: "No notifications ready.",
    digest: "Digest",
    immediate: "Update",
    dismiss: "Dismiss Notification",
    settings: "Notification Settings",
    alertRules: "Alert Rules",
    openSource: {
      thread: "Open Conversation",
      artifact: "Open Artifact",
      run: "Open Run",
      rule: "Open Alert Rule",
      agent: "Open Agent",
      project: "Open Project",
    },
    failed: "Notifications could not be loaded.",
    deliveryFailed:
      "Notification delivery status could not be loaded. Your messages are still available.",
    dismissDigest: (count: number) => `Dismiss Digest (${count} Updates)`,
    dismissFailed:
      "This notification could not be dismissed. Choose Dismiss Notification to try again.",
    items: (count: number) => `${count} updates`,
    description:
      "Console updates arrive immediately or in hourly digests. Quiet hours delay delivery.",
  },
  agentReview: {
    title: "Pull request reviews",
    hint: "How the agent's reviews end. The host chooses from the findings and this policy. Saved with the next revision.",
    approve: "Approve pull requests",
    approves: { never: "Never", when_clean: "When clean" },
    approveHint: {
      never: "Reviews comment or request changes, and never approve.",
      when_clean:
        "The host approves only when the review is clean, checks pass and policy allows. The model never approves.",
    },
    blockOn: "Block on",
    blockOnHint: "Findings at or above this level request changes.",
    severities: { error: "Error", warning: "Warning", info: "Info" },
  },
  agentSkills: {
    title: "Skills",
    hint: "Always puts a skill in every turn, at most 4. When needed runs it as a sub-agent when a task calls for it.",
    add: "Add Skill",
    empty: "It uses no skills.",
    use: (name: string) => `How it uses ${name}`,
    always: "Always",
    needed: "When needed",
    owners: { workspace: "Workspace", project: "Project", personal: "Personal" },
    any: "Any published skill",
    anyHint: "When needed, it may run any Workspace or Project skill where it runs.",
    repository: "From the repository's settings.",
    elsewhere: "Not in a library it can read here. A run looks for it in its own project.",
    full: "At most 4 skills are Always.",
    personalOnly: "A Personal skill can only be Always.",
    covered: "Any published skill already covers it.",
    offByPolicy:
      "When needed is off. The action policy does not let this agent call other agents, and When needed skills run as sub-agents.",
    offByAlways: (name: string) =>
      `When needed is off while ${name} is Always. Its tool limit leaves out use_skill, which runs When needed skills.`,
    saveFirst: "Create the agent first.",
    stale: "The agent changed after its Always skills were kept. They stop until you keep them.",
    keep: "Keep Always Skills",
    unreadable: "Reading the skill library requires access to projects. Saved skills are kept.",
    failed: "The skill library could not be read.",
    saveFailed: "The Always skills could not be saved.",
    save: "Save Skills",
  },
  agentSkillDefaults: {
    inspect: (name: string, version: number) => `Open ${name}, Version ${version}, in a new tab`,
    tools: "Tool Restrictions",
    noTools: "No Tools",
    agentTools: "Not Restricted",
    review: "Review Default Skills",
    needsReview: "Default skills need review before another turn can start.",
    title: "Default skills",
    help: "Choose up to four published revisions. Every turn uses these exact instructions and their tool restrictions.",
    scope: "Skill library scope",
    workspace: "Workspace",
    personal: "Personal",
    empty: "No published skills in this scope.",
    selected: "Selected revisions",
    savedRevision: "Saved skill revision",
    remove: "Remove",
    save: "Save Default Skills",
    reload: "Reload Saved Bindings",
    saved: "Default skills saved.",
    loading: "Loading default skills",
    failed: "Default skills could not be loaded or saved.",
    stale: "The agent changed. Review these defaults against its current revision before saving.",
    readOnly: "Default skills are read only.",
    unavailable: "Reading available skill revisions requires access to the project library.",
    version: (version: number) => `Version ${version}`,
  },
  skillsLibrary: {
    import: "Import Folder",
    importHint: "Choose a skill folder containing SKILL.md and its supporting files.",
    search: "Search Skills",
    allSkills: "All Skills",
    overview: "Overview",
    contents: "Contents",
    versions: "Versions",
    files: "Skill Files",
    preview: "Preview",
    source: "Source",
    editor: "File Contents",
    addFile: "Add File",
    removeFile: "Remove File",
    filePath: "File Path",
    filePathHint: "For example, references/style.md or scripts/report.py",
    invalidFilePath:
      "Choose a unique path inside this skill folder. A skill can contain up to 64 files.",
    binaryFile: "This file contains binary content. Download the folder to open it.",
    download: "Download Folder",
    newFolder: "Create Skill Folder",
    initialInstructions: "Describe when to use this skill and the steps to follow.",
    selectedMissing: "The selected file is not in this revision.",
    loadFailed: "Skills could not be loaded. Try again.",
    saveFailed: "The draft could not be saved. Your changes are still here.",
    noMatches: "No skills match this search.",
    projects: "Projects",
    back: "Back to Skills",
    folderHint:
      "Each folder holds SKILL.md and its supporting files. Changes are saved as new drafts.",
    changes: "Unsaved changes",
    discardChanges: "Discard Changes",
    cancel: "Cancel",
    clean: "Saved revision",
    retry: "Retry",

    usedBy: "Used By",
    noUses: "No readable agent default bindings use this revision.",
    loadingUses: "Loading agent bindings",
    usesFailed: "Agent bindings could not be loaded.",
    bindingNeedsReview: "Agent revision needs skill review",
    moreUses: "More readable agent bindings match this revision. Open Agents to review them.",
    versionUnavailable: "This skill revision is not available.",
    title: "Skills",
    description: "Reusable skill folders, ready to inspect, edit and use in your work.",
    scope: "Scope",
    personal: "Personal",
    project: "Project",
    workspace: "Workspace",
    projectName: "Project",
    new: "New Skill",
    name: "Name",
    purpose: "Purpose",
    inputs: "Inputs",
    outputs: "Outputs",
    steps: "Instructions",
    tools: "Allowed Tools",
    toolsHint:
      "Exact tool names, one per line. Empty permits no tools. Agent and workspace restrictions still apply.",
    limitTools: "Limit the tools of a run that uses this skill",
    toolsFromSkillFile:
      "Imported: the limit is what SKILL.md declares in allowed-tools. Saving here sets it instead.",
    toolsUnlimited:
      "Not limited: a run that uses this skill keeps the agent's own tools. Its supporting files are always readable.",
    save: "Save Draft",
    draft: "Draft",
    published: "Published",
    version: "Version",
    empty: "No skills here yet",
    emptyHint: "Create a skill, or import a folder that holds a SKILL.md.",
    failed: "The skill library could not be loaded or changed.",
    test: "Test Skill",
    agent: "Test Agent",
    request: "Test Request",
    testHint:
      "Tests use the exact selected version. Every permitted action requires approval, except reading the skill's own files.",
    personalTestLocation: "This test runs in your personal project.",
    testProjectUnavailable:
      "Your personal test project is not available yet. Reload the library and try again.",
    testAgentsLoading: "Loading agents available in the test project",
    testAgentsUnavailable:
      "Available test agents could not be loaded. Reload the library and try again.",
    noTestAgents:
      "No listed agent is available in this test project. Choose another test project or review the agent's home.",
    publish: "Publish Version",
    publishNeedsTest: "Complete a readable test for this exact revision before publishing.",
    publishNeedsCleanTest:
      "No finished test of this revision passed. Open a test to see why, fix the skill and test again before publishing.",
    testFailed: "Test failed",
    testUnknown: "Result unknown",
    testWarned: "Passed with warnings",
    testPending:
      "A test for this revision is still waiting or running. Open its conversation to review progress.",
    promotion: "Promote to Another Scope",
    promote: "Create Promotion Draft",
    promotionHint:
      "The destination can read the copied instructions. Promotion creates a draft that must be tested before publication.",
    testRun: "Open Test Conversation",
    testUses: "Agents That Tested This Version",
    refresh: "Refresh",
    provenance: "Promoted From",
    readOnly: "You may read this scope. Its owners manage revisions.",
    /** A skill's uses in the last 13 weeks, by every revision, in one line (RFC 0020). */
    used: (u: {
      runs: number;
      projects: number;
      people: number;
      more_projects?: boolean;
      more_people?: boolean;
    }) => {
      if (u.runs === 0) return "Not used in 90 days";
      const times = u.runs === 1 ? "once" : `${u.runs} times`;
      const projects = u.more_projects
        ? `${u.projects} or more projects`
        : `${u.projects} ${u.projects === 1 ? "project" : "projects"}`;
      const people = u.more_people
        ? `${u.people} or more people`
        : `${u.people} ${u.people === 1 ? "person" : "people"}`;
      return `Used ${times} in ${projects} by ${people}`;
    },
    /** Propose to Workspace: an owner of a project offers one of its published skills (RFC 0020). */
    propose: "Propose to Workspace",
    proposeChecking: "Checking the skill",
    proposeFailed: "The skill could not be checked. Try again.",
    evidence: "Evidence",
    tested: "A test of this version passed",
    untested: "No test of this version passed",
    ratings: (up: number, down: number) =>
      up + down === 0 ? "No ratings yet" : `${up} rated up, ${down} rated down`,
    inProjects: (titles: string) => `In ${titles}`,
    sessions: "Sessions",
    hiddenSessions: (n: number) =>
      n === 1 ? "1 session you cannot read" : `${n} sessions you cannot read`,
    openSession: (n: number) => `Session ${n}`,
    findings: "Check",
    checkClean: "Nothing to remove: no personal data and no word that names the project.",
    personalFinding: (label: string) => `Personal data or a secret (${label})`,
    personalBlocks: "Remove it, publish the skill again, then propose it.",
    /** What a project term names, by its label. */
    termLabels: {
      project: "the project's name",
      customer: "the project's customer",
      channel: "a channel of the project",
      member: "a member of the project",
      repository: "a repository of the project",
    } as Record<string, string>,
    termFinding: (word: string, label: string, labels: Record<string, string>) =>
      `${word} is ${labels[label] ?? label}`,
    termWaits: "A reviewer must allow this word before approving, or you can remove it.",
    where: (file: string, line: number) => `${file}, line ${line}`,
    send: "Send",
    sent: "Sent to the workspace's reviewers.",
    waiting: "This skill is proposed already. It waits for review.",
    /** Review Proposal: a reviewer approves or declines it. */
    proposals: "Proposals",
    proposalTitle: (project: string, skill: string) => `${project} proposes ${skill}`,
    proposedBy: (name: string, when: string) => `Proposed by ${name}, ${when}`,
    proposalFailed: "The proposal could not be loaded.",
    proposalStates: { open: "Open", approved: "Approved", declined: "Declined" } as Record<
      string,
      string
    >,
    allow: (word: string) => `Allow ${word}`,
    approve: "Approve",
    approved: "Approved. Test the workspace draft, then publish it.",
    decline: "Decline",
    declineReason: "Reason",
    declined: "Declined. The proposer was told why.",
  },
  personalAgents: {
    title: "My Agents",
    description: "Your private agents. Only you see them.",
    empty: "No private agents yet.",
    failed: "Your agents could not be loaded or changed.",
    pause: "Pause",
    resume: "Resume",
    settings: "Agent Settings",
    add: "Change Access",
    project: "Access",
    review: "Review Access",
    confirm: "Confirm Access",
    cancel: "Cancel",
    audience:
      "Members of this project will see this agent and read its configuration. It will no longer be private.",
    create: "Create Agent",
  },
  emailNotifications: {
    subject: "Humagen updates",
    single: "You have 1 update to review in Humagen.",
    multiple: "You have {count} updates to review in Humagen.",
    footer: "Notification preferences and quiet hours are available in Humagen.",
  },
  personalPreferences: {
    profile: "Profile",
    privacy: "Privacy",
    agents: "My Agents",
    displayName: "Display Name",
    displayNameHint: "Use the name you want people and agents to see.",
    briefingHint: "Describe the detail, tone and format that help you work.",
    role: "Role",
    connections: "Connected Accounts",
    memory: "Review My Memory",
    emailChanged: "Email preferences changed elsewhere. Review the current choice and save again.",
    emailDescription:
      "Email uses your event preferences, digest schedule and quiet hours. Open Humagen to read the updates.",
    email: "Email",
    deliveryUnavailable:
      "Email delivery is not configured. Console notifications use the choices below; your inbox history stays available.",
    lastAgentUse: "Last Agent Access",
    grantedScopes: "Granted Scopes",
    scopesUnknown: "Not Reported by This Connection",
    neverUsed: "Not Used Yet",
    title: "You",
    description: "How agents brief you, your notification choices, and your private defaults.",
    briefing: "How Should Agents Brief You?",
    notifications: "Notifications",
    quiet: "Quiet Hours",
    start: "Start",
    end: "End",
    timezone: "Time Zone",
    save: "Save Preferences",
    saved: "Preferences saved.",
    failed: "Your preferences could not be loaded or saved.",
    immediate: "Immediately",
    digest: "Digest",
    off: "Off",
    remember: "Remember How I Work",
    rememberHint:
      "Let Humagen learn useful preferences from private conversations. Review or forget them in Memory.",
    personalMemory: "Allow My Personal Memory in Project Turns",
    personalMemoryHint: "Let agents use your personal memory when responding to you in a project.",
    manualApprovals: "Use Manual for new sessions",
    manualApprovalsHint:
      "New sessions start in Auto by default. You can change the mode in each session.",
    suggestSkills: "Suggest Skills as I Type",
    suggestSkillsHint:
      "Offer up to three skills that match what you write. Nothing is used until you pick one.",
    privateTitle: "Private by default",
    memorySettings: "Personal memory",
    descriptions: {
      profile: "Your identity and how you want agents to respond.",
      notifications: "Choose which updates reach you and when.",
      privacy: "Control what agents remember and where it can be used.",
      agents: "Manage the agents that work with you.",
    },
    privateDefault: "New conversations start private. Sharing requires an audience review.",
    priorities: { urgent: "Urgent alerts", normal: "Normal alerts", low: "Low-priority alerts" },
    priorityHint:
      "Choose how alerts by priority, approvals and questions reach you. Quiet hours apply to delivery; alerts remain in the alert center.",
    /** Shown by this browser while Humagen is in the background. Kept on this device, not with the preferences. */
    browser: "Browser notifications",
    browserHint:
      "Show a notification on this device when an update reaches you while Humagen is in the background.",
    browserBlocked: "This browser blocks notifications from this site. Allow them in its settings.",
    browserUnsupported: "This browser cannot show notifications.",
    /** A browser notification's text: the one update, or how many a digest holds. */
    browserUpdates: (n: number) => `${n} updates`,
    events: {
      approval: "Approvals",
      clarification: "Questions",
      failure: "Failures",
      result: "Results",
      mention: "Mentions",
      announcement: "Announcements",
      memory: "Memory Review",
      budget: "Budget",
      artifact: "Files",
      alert: "Alerts",
    },
  },
  savedFiles: {
    title: "Files",
    mine: "My Files",
    shared: "Shared with Me",
    project: "Project Files",
    sources: "Connected Sources",
    upload: "Upload File",
    download: "Download",
    save: "Save to My Files",
    saved: "Saved to My Files.",
    publish: "Publish to Project",
    published: "Published to Project Files.",
    attach: "Choose Saved File",
    attachNote: "Sending a file shares a copy with this conversation.",
    projectPick: "Choose a project",
    share: "Share Version",
    sharedVersion: "Version shared.",
    version: (version: number) => `Version ${version}`,
    browse: "Browse Saved Files",
    verify: "Verify Version",
    verifyPrompt: (version: number) =>
      `/verify-work Independently verify the attached file at saved version ${version}. Use the original request and current sources. Ask for missing criteria. Report observed checks and evidence.`,
    shareFind: "Find a person by name or handle",
    shareNote: "The recipient can open this version. Later edits stay private.",
    incomingEmpty: "No files shared with you",
    outgoingEmpty: "You have not shared any files",
    outgoing: "Shared by me",
    revoke: "Revoke Access",
    retry: "Retry",
    noPeople: "No matching people",
    failed: "Files could not be loaded.",
    find: "Find a file",
    searchDeliverables: "Search deliverables",
    connectGitHub: "GitHub repositories",
    connectKnowledge: "Knowledge sources",
    connectApps: "Connected apps",
    /** An empty My Files or Project Files tree. */
    empty: "No files yet",
  },
  /**
   * The page that holds files, deliverables and knowledge in one list
   * (FilesPage.tsx). Its name is `navigation.files`; nothing here repeats it.
   */
  materials: {
    search: "Search",
    searchHint: "Search by name",
    where: "Where",
    everywhere: "Everywhere",
    mine: "Mine",
    sharedWithMe: "Shared with me",
    sharedByMe: "Shared by me",
    anyProject: "Any project",
    madeBy: "Made by",
    anyone: "Made by anyone",
    me: "Made by me",
    anyAgent: "Made by agents",
    agent: (name: string) => `@${name}`,
    kind: "Kind",
    anyKind: "Any kind",
    knowledge: "Knowledge",
    files: "Files",
    deliverables: "Deliverables",
    /** Nothing at all yet, before any search or filter. */
    empty: "Nothing here yet",
    /** A search or a filter hides everything there is. */
    noMatch: "Nothing matches",
    clear: "Clear Filters",
    from: (who: string) => `From @${who}`,
    to: (who: string) => `To @${who}`,
    columns: { name: "Name", where: "Where", kind: "Kind", size: "Size" },
    showMore: "Show More",
    moreProjects: (n: number) =>
      `Files of ${n} more ${n === 1 ? "project show" : "projects show"} when you choose one under Where.`,
    uploaded: (name: string) => `${name} uploaded.`,
    exists: "A file with that name already exists.",
    filesFailed: "Some files could not be loaded.",
    deliverablesFailed: "Deliverables could not be loaded.",
    revoke: "Revoke Access",
    revokeAsk: (file: string, who: string) => `Stop sharing ${file} with @${who}?`,
  },
  memoryFiles: {
    views: "Memory views",
    notes: "Notes",
    files: "Files",
    browse: "Memory files",
    empty: "No files in this memory yet.",
    loadFailed: "The files could not be loaded. Try again.",
    fileFailed: "This file could not be read. Try again.",
    historyFailed: "The versions could not be loaded. Try again.",
    actionFailed: "That did not go through. Nothing was changed.",
    retry: "Retry",
    binary: "This file is not text, so it cannot be shown here.",
    tooLarge: (size: string) => `This file is ${size}, which is too large to show here.`,
    history: "Versions",
    version: (n: number) => `Version ${n}`,
    newest: "Newest",
    viewing: (n: number) => `Showing every file as it was at version ${n}.`,
    restoredFrom: (n: number) => `Restored from version ${n}`,
    view: "View",
    backToNewest: "Back to Newest",
    restore: "Restore",
    restoreAsk: (n: number) =>
      `Restore every file in this memory to version ${n}? Files changed since then go back to how they were.`,
    restored: (n: number) => `Every file was restored to version ${n}.`,
    edit: "Edit",
    cancel: "Cancel",
    saved: (n: number) => `Saved as version ${n}.`,
    conflict: "This file changed since it was read. Your text is still here and was not saved.",
    loadLatest: "Load Latest Version",
    latestFailed: "The latest version could not be loaded. Your text is still here.",
    newFile: "New File",
    newPath: "Path of the new file",
    create: "Create",
    pathInvalid: "Enter a path inside this memory, such as notes/plan.md.",
    pathTaken: "A file with this path already exists.",
    newDraft: (path: string) => `New file ${path}. It is created when you save.`,
    delete: "Delete",
    deleteAsk: (path: string) => `Delete ${path}? Earlier versions keep it.`,
    deleted: (path: string) => `${path} was deleted.`,
    deleteConflict:
      "This file changed since it was read, so it was not deleted. The newest version is shown.",
    fileHistory: "Versions of this file",
    fileVersion: (path: string, n: number) => `${path} at version ${n}`,
    fileHistoryFailed: "This file's versions could not be loaded. Try again.",
    removed: "Removed",
    leaveDraft: "Leave and discard your unsaved changes to this memory file?",
    proposals: "Proposed changes",
    proposalBy: (who: string) => `Proposed by ${who}`,
    proposalOn: (n: number) => `On version ${n}`,
    removes: "Removes",
    writes: "Writes",
    approve: "Approve",
    discard: "Discard",
    more: "Load More",
  },
  /**
   * An agent's memory and a person's own, kept the same way: the notes as one
   * document, a bar to ask it or ask it to change, and its settings rows.
   */
  memoryKeeping: {
    ask: {
      label: "Ask or update memory",
      placeholder: "Ask or update this memory",
      thinking: "Reading memory",
      used: (n: number) => `From ${n} ${n === 1 ? "note" : "notes"}`,
      proposed: (n: number) =>
        `${n} ${n === 1 ? "change waits" : "changes wait"} for you under Proposed.`,
      dismiss: "Dismiss Answer",
      noAgent: "Choose a memory agent in Settings → Events → A turn ends.",
      failed: "The memory could not be asked. Try again.",
    },
    proposal: {
      change: "Change",
      forget: "Forget",
      was: "Was",
    },
    agent: {
      title: "Settings",
      on: "Memory",
      onHint: (agent: string) =>
        `On, ${agent} is sent these notes in each conversation, and new ones are proposed after a turn.`,
      offHint: "Off, the notes are kept but not sent, and nothing new is proposed.",
      writer: "Written by",
      writerHint: "Proposes notes after each turn. Each one waits for a person to keep it.",
      noWriter: "No agent",
      changeWriter: "Change",
      deleteAll: "Delete all memory",
      deleteHint: "Deletes every note and proposal, with their history.",
    },
    personal: {
      remember: "Remember things about you",
      rememberHint:
        "Humagen proposes notes from your private conversations. Each one waits for you to keep it.",
      summary: "What Humagen remembers",
      summaryHint: (n: number, updated: string) =>
        n === 0 ? "Nothing yet." : `${n} ${n === 1 ? "note" : "notes"}, updated ${updated}`,
      manage: "Manage",
      tools: "Learn from conversations that used tools",
      toolsHint:
        "Allow notes from conversations where an agent used connected tools or your accounts.",
      projects: "Use in project conversations",
      projectsHint: "Agents are sent your memory when they answer you in a project.",
      deleteAll: "Delete all memory",
      deleteHint: "Deletes every note Humagen keeps about you, with its history.",
      title: "Your memory",
      updated: (ago: string) => `Updated ${ago}`,
      empty: "Nothing remembered yet.",
      saveFailed: "Your memory settings could not be saved.",
    },
    confirm: {
      title: "Delete all memory?",
      body: "Every note and proposal is deleted, with its history. This cannot be undone.",
      delete: "Delete All",
      cancel: "Cancel",
      failed: "The memory could not be deleted.",
    },
    close: "Close",
    deleted: "Memory deleted.",
  },
  memoryLibrary: {
    chains: "Memory Chains",
    searchChains: "Find a Chain",
    projects: "Projects",
    agents: "Agents",
    entries: "Retained Entries",
    review: "Needs Review",
    add: "Add Memory",
    chat: "Chat With Memory",
    chatHint: "Start a private conversation using the confirmed memory available in this context.",
    chatQuestion:
      "Help me review the confirmed memory available in this context. Summarize what we have learned and point out anything that may need updating.",
    chatUnavailable: "A private conversation is not available in this context.",
    management: "Management",
    configured: "Automatic proposals configured",
    manual: "Reviewed additions and promotions",
    opt_in_required: "Personal learning is off",
    disabled: "Automatic learning is not configured",
    unavailable: "Automatic learning is unavailable here",
    managementHint:
      "The system proposes lasting context from eligible conversations. Confirmed entries are used according to the context's access rules.",
    personalManagementHint:
      "Personal learning uses your private conversations when enabled. New suggestions wait for your review.",
    manualManagementHint:
      "Workspace memory is maintained through reviewed additions and promotions.",
    preferences: "Memory Preferences",
    chainMissing: "This memory chain is not available. Choose one you can access.",
    loadFailed: "Memory could not be loaded. Try again.",
    catalogFailed: "Memory chains could not be loaded. Try again.",
    mutationFailed: "The change could not be saved. Your entries and draft are still here.",
    retry: "Retry",
    back: "Back to Entries",
    created: "Created",
    details: "Entry Details",
    corrected: "Last Corrected",
    fileMissing: "This entry is no longer available in this chain.",
    chainSearchHint: "Search to find other project and agent chains.",

    promote: "Propose to Project",
    destination: "Destination Project",
    promotionReview:
      "The selected text, kind and expiry will be shared with this project. Its owners must confirm the new suggestion. Original private provenance stays private.",
    promotionSaved: "Suggested to the project. Its owners will review it.",

    search: "Search Memory",
    scope: "Scope",
    workspace: "Workspace",
    project: "Project",
    agent: "Agent",
    owner: "Owner",
    edit: "Edit",
    cancel: "Cancel",
    saveEdit: "Save Correction",
    discard: "Discard",
    openSource: "Open Source",
    noMatches: "No memory matches this search.",
    readOnly: "You may read these notes. Their owners review and correct them.",
    emptyScope: "Choose a project or agent.",

    title: "Memory",
    approve: "Keep",
    description: "A managed record of what you and your agents learn, kept in the right context.",
    personal: "Personal",
    text: "What Should Be Remembered?",
    kind: "Kind",
    expires: "Expires",
    save: "Remember",
    forget: "Forget",
    empty: "No memory in this scope yet.",
    failed: "Memory could not be loaded or saved.",
    fact: "Fact",
    risk: "Risk",
    decision: "Decision",
    preference: "Preference",
    person: "Person",
    confirmed: "Confirmed",
    suggested: "Suggested",
    expired: "Expired",
    uses: "Uses",
    source: "Provenance",
    never: "No Expiry",
  },
  health: {
    title: "Health",
    lede: "Whether the platform and each model provider are working, checked every 30 seconds. Each bar is one check, oldest on the left.",
    loading: "Checking each component.",
    failed: "Health could not be loaded.",
    status: { operational: "Operational", degraded: "Degraded", down: "Down" },
    banner: {
      operational: "All systems operational",
      // Degraded is slow, or a store kept in memory that is lost on restart, or tools on this host.
      degraded: "Some systems need attention",
      down: "Some systems are down",
    },
    checked: (time: string) => `Checked at ${time}`,
    uptime: (percent: number, checks: number) =>
      `${percent}% working over the last ${checks} ${checks === 1 ? "check" : "checks"}`,
  },
  audit: {
    dateRange: "Date range",
    rangeDefault: "Last 24 Hours",
    clearRange: "Reset Range",
    invalidRange: "Choose a valid time window of no more than 31 days.",
    details: "Event Details",
    resourceID: "Resource ID",
    eventID: "Event ID",
    time: "Time",
    actions: "Actions",
    outcomes: { succeeded: "Succeeded", failed: "Failed", pending: "Pending" },
    domains: {
      project: "Projects",
      agent: "Agents",
      skill: "Skills",
      memory: "Memory",
      source: "Sources",
      credential: "Credentials",
      action_policy: "Action policies",
      assignment: "Assignments",
      call_policy: "Agent call policies",
    },
    actor: "Actor",
    domain: "Domain",
    from: "From",
    to: "To",
    apply: "Apply Filters",
    /** The one control the filters fold behind on a phone. */
    filter: "Filter",
    export: "Export CSV",
    open: "Open Resource",
    allDomains: "All domains",
    csvColumns: [
      "ID",
      "When",
      "Actor",
      "Action",
      "Resource",
      "Resource ID",
      "Outcome",
      "Rule",
      "Route",
      "Before",
      "After",
    ],

    title: "Audit",
    changes: "Workspace changes",
    description:
      "Workspace changes in the last 24 hours. Pending means completion could not yet be confirmed.",
    empty: "No recorded changes in this window.",
    /** Said under the break-glass reads, which are not paged. */
    limited: "Showing at most 100 records, newest first.",
    /** Every record read so far is a read listed above, and older records follow: Load More reads them. */
    hiddenByReads: "The newest records in this window are all reads listed above.",
    failed: "The audit could not be loaded.",
    before: "Before",
    after: "After",
    refresh: "Refresh",
    route: "Route",
    rule: "Rule",
  },
  readAudit: {
    label: "Read Audit",
    denied: "Only workspace administrators may read this audit.",
    title: "Break-glass reads",
    description:
      "Reads allowed only by project governance in the last 24 hours. Showing at most 100 records, newest first.",
    empty: "No break-glass reads in the last 24 hours.",
    failed: "The read audit could not be loaded.",
  },
  approve: "Approve",
  askApproval: "Ask a Question",
  declineAction: "Decline",
  cancel: "Cancel",
  edit: "Edit",
  confirmDestructive: {
    title: "Are you sure?",
    text: "This can't be undone.",
    confirm: "Yes, Continue",
    deny: "Go Back",
  },
  actingAs: (who: string) => `Will run as ${who}`,
  actsForPerson:
    "Uses the credentials of the person this run acts for. Only they may change its arguments.",
  actsForPersonIn: (calls: string[]) =>
    `${calls.join("; ")}: ${calls.length === 1 ? "uses" : "use"} the credentials of the person this run acts for. Only they may change ${calls.length === 1 ? "its" : "their"} arguments.`,
  expires: (time: string) => `Expires ${time}`,
  approvedBy: (by: string, time: string) => `Approved by ${by} | ${time}`,
  rejected: "Rejected, I won't run it.",
  rejectedBy: (by: string, time: string) => `Rejected by ${by} | ${time}`,
  timedOut: "Timed out, I didn't run it.",
  cancelled: "Cancelled, the request was stopped.",
  somethingElse: "Something Else",
  answeredBy: (by: string, choice: string, time: string) => `${by} chose ${choice} | ${time}`,
  /** A question answered in words, not by picking one of its options. */
  repliedBy: (by: string, text: string, time: string) => `${by} answered "${text}" | ${time}`,
  declinedBy: (by: string, time: string) => `Declined by ${by} | ${time}`,
  /** A question nobody answered in time: what applied instead, as the platform words it. */
  questionExpired: "Nobody answered in time",
  /** A question whose run stopped or ended before anyone answered. `why` is the platform's words. */
  questionCancelled: (why?: string) =>
    why ? `Not answered. ${why}` : "Not answered. The run ended first",
  approvalNeeded: (summary: string) => `Approval needed: ${summary}`,
  /** The approval agent's view of a call, on its approval card. */
  judgement: {
    by: "Approval agent",
    decision: { allow: "Allowed", deny: "Denied", ask: "Asked a person" },
    /** A question the approval agent answered in a session set to Auto (DES-079). */
    answered: "Answered by the approval agent",
    basedOn: (references: string[]) => `Based on: ${references.join("; ")}`,
  },
  /** A run the platform held at a limit, for a person to grant it more or stop it. */
  /** A code review an agent submitted (`submit_review`), or answered with in a legacy format. */
  reviewReport: {
    title: "Review",
    /** The verdict, as a status beside the title. */
    verdict: {
      approve: "Approved",
      comment: "Commented",
      request_changes: "Changes requested",
    },
    unverified: "Unverified",
    openSession: "Open Session",
    openStep: "Open Step",
    /** The commit the review read, beside the title. */
    commit: (sha: string) => `Commit ${sha}`,
    preparing: "Preparing the review",
    severity: "Findings by severity",
    group: { error: "Errors", warning: "Warnings", info: "Info" },
    count: {
      error: (n: number) => `${n} ${n === 1 ? "error" : "errors"}`,
      warning: (n: number) => `${n} ${n === 1 ? "warning" : "warnings"}`,
      info: (n: number) => `${n} info`,
    },
    suggestion: "Suggestion",
    evidence: "Evidence",
    /** Where Slack shows the words to ask with, since its composer is its own. */
    followUpPrompt: "To follow up, ask",
    followUp: "Ask Follow-up",
    followUpLabel: (title: string) => `Ask a follow-up about ${title}`,
    noFindings: "No findings reported. See the summary and notes for the review's scope.",
    foundBy: (agent: string) => `Found by ${agent}`,
    comments: "Notes",
    related: "Related",
    summary: "Summary",
    findings: "Findings",
    /** Shown code of a piece of evidence, read at the commit it cites. */
    source: {
      open: "Open on GitHub",
      loading: "Reading the lines at that commit",
      failed: "The lines could not be read here.",
      /** Read aloud before the place it opens, such as pkg/a.go:12. */
      show: "Show the code at",
    },
    copyMarkdown: "Copy as Markdown",
    copied: "Copied",
    /** The one-line point, for notifications and screen readers. */
    point: (counts: string, summary: string) => `Review: ${counts}. ${summary}`,
  },
  budgetHold: {
    grant: (amount: string) => `Grant ${amount}`,
    stop: "Stop Run",
    limit: "Limit",
    used: "Used",
    granted: "Granted already",
    grants: "Grants",
    stopped: "Stopped at its limit.",
    stoppedBy: (by: string, time: string) => `Stopped by ${by} | ${time}`,
  },
  inputNeeded: (question: string) => `Input needed: ${question}`,
  planWorking: "Working",
  planDone: (seconds: number) => `Worked for ${seconds}s`,
  planError: "Error",
  planStopped: "Stopped",
  failedTitle: "Couldn't finish",
  stopped: "Okay, I stopped.",
  retry: "Retry",
  sources: "Sources",
  /** The one link a message closes with: the address itself, and nothing around it. */
  runLink: (url: string) => `[${url}](${url})`,
  disclaimer: (name: string) =>
    `${name} is AI and can make mistakes. Double-check its answers before you rely on them.`,
  /** Under an answer, where the host can move the conversation into a code channel. */
  continueInCodeChannel: "Continue in a Code Channel",
  helpful: "Helpful",
  notHelpful: "Not helpful",
  /** Asked after a rating. Answering is optional; the rating is already recorded. */
  feedbackPrompt: {
    askUp: "What was helpful?",
    askDown: "What went wrong?",
    placeholder: "Add a comment (optional)",
    send: "Send",
    skip: "Skip",
    thanks: "Thanks for the feedback",
    reasons: [
      { id: "wrong", label: "Wrong" },
      { id: "incomplete", label: "Incomplete" },
      { id: "slow", label: "Too slow" },
      { id: "other", label: "Other" },
    ],
  },
  evalCandidates: {
    title: "From feedback",
    asked: "Asked",
    addToSuite: "Add to Suite",
    dismiss: "Dismiss",
    suite: "Suite",
    passesWhen: "The answer passes when it",
    check: "Check",
    checkValue: "Value",
    addCheck: "Add Check",
    removeCheck: "Remove check",
    confirm: "Add Case",
    cancel: "Cancel",
    noSuite: "This agent has no eval yet. Create one, then add this question to it.",
    checkKinds: {
      contains: "Contains",
      not_contains: "Does not contain",
      matches: "Matches pattern",
      equals: "Equals",
      within_ms: "Answers within (ms)",
    },
    loadFailed: "The feedback could not be read.",
    acceptFailed: "The question could not be added to the suite.",
    dismissFailed: "The feedback could not be dismissed.",
    /**
     * Draft a Fix, at the right of the From feedback heading: the person's own
     * message to the entry agent in the agent's manage session, which asks for
     * a fix in four steps (RFC 0019). It names the agent by its handle in code,
     * as the builder's tools take it, and never with an @, which would hand
     * the message to that agent.
     */
    draftFix: "Draft a Fix",
    drafting: "Opening…",
    draftFailed: "The fix could not be started. Try again.",
    brief: (agent: string) =>
      [
        `Draft a fix for \`${agent}\` from the feedback on its answers.`,
        "",
        "1. Read the feedback with `read_agent_evals`, and name the pattern in one or two sentences.",
        "2. If the agent has no suite, write cases with explicit checks with `write_eval_suite`.",
        "3. Preview one change with `preview_agent_change`, and show the change card.",
        "4. Apply it only after approval.",
      ].join("\n"),
  },
  /**
   * A suggestion (RFC 0019): a Low alert that workspace maintenance raises for
   * the people who can act on it, listed in Alerts under the source
   * Suggestion. Its button opens the page that does the job, and its check
   * mark dismisses it, which the next pass keeps.
   */
  suggestions: {
    /** A suggestion's button, by its kind. A kind added later adds its row here. */
    buttons: {
      "agent.flagged": "Review Feedback",
      "agent.unused": "Review Agent",
      "agent.no_manager": "Assign Manager",
      "project.weekly_update": "Add Weekly Update",
      "skill.proposed": "Review Proposal",
    } as Record<string, string>,
    /** The button of a kind this console does not know yet. */
    open: "Open",
    /** The row's check mark, which reads Dismiss on every screen, phones too. */
    dismiss: "Dismiss",
    /** In the row's ⋯: it opens again in a week. */
    snoozeWeek: "Snooze a Week",
    /** Each kind by what it is about, plural, for muting. A kind added later adds its row here. */
    kinds: {
      "agent.flagged": "Flagged answers",
      "agent.unused": "Unused agents",
      "agent.no_manager": "Agents with no manager",
      "project.weekly_update": "Weekly update ideas",
      "skill.proposed": "Skill proposals",
    } as Record<string, string>,
    /** Said once, beside Undo, by the dismissal that muted a kind. */
    muted: (kinds: string) =>
      `You dismissed three of these, so ${kinds} are muted. Turn them on again in Notifications.`,
    /** Notifications: the muted kinds, each with Turn On. */
    mutedTitle: "Muted suggestions",
    turnOn: "Turn On",
    turnOnFailed: "That kind could not be turned on. Try again.",
  },
  agentHealth: {
    label: "Agent health",
    status: { untested: "Not checked yet", healthy: "Healthy", needs_review: "Needs review" },
    summary: (passed: number, samples: number, rate: number) =>
      `${passed} of ${samples} recent ${samples === 1 ? "run" : "runs"} passed their checks (${rate}%)`,
    about: "How evaluation works",
    aboutRuns:
      "Each run is checked as it finishes: it completed, its tools worked, and a Slack answer kept to its word budget.",
    aboutSuites:
      "Eval suites send this agent fixed questions, by hand or on a schedule, and check the answers. Every check is exact, never a model's opinion.",
    aboutFeedback: "A run rated down with a reason waits for review before it becomes a case.",
    docs: "Evaluation Docs",
    docsUrl: "https://docs.urmzd.com/humagen/reference/prompt-evaluations/",
    refresh: "Refresh health",
    updated: (when: string) => `Updated ${when}`,
    failed: "Agent health could not be loaded.",
    runs: "Recent runs",
    passRate: "Pass rate",
    window: (n: number, oldest: string) => `Last ${n} ${n === 1 ? "run" : "runs"}, since ${oldest}`,
    topFailing: "Fails most",
    failingCount: (n: number) => `${n} ${n === 1 ? "run" : "runs"}`,
    noFailing: "Nothing failing",
    noRuns: "Runs are checked as they finish.",
    checks: {
      word_budget: "Word budget",
      answer_first: "Answers first",
      completed: "Completed",
      tool_errors: "Tool errors",
      cost: "Cost limit",
      duration: "Time limit",
      evidence: "Linked evidence",
      format: "Review format",
    } as Partial<Record<string, string>>,
    suites: "Eval suites",
    noSuites: "No eval suites yet",
    addSuite: "Add Eval Suite",
    notRun: "Not run yet",
    result: (passed: number, total: number) => `${passed} of ${total} passed`,
    outcome: { running: "Running", passed: "Passed", failed: "Failed", errored: "Errored" },
    runNow: "Run Now",
    runNowFor: (suite: string) => `Run ${suite} now`,
    runFailed: "The suite could not be started.",
    feedback: "Feedback",
    flagged: (n: number, more = false) =>
      more
        ? `${n}+ runs flagged for review`
        : `${n} ${n === 1 ? "run" : "runs"} flagged for review`,
    failures: "Failed checks",
    revisionAt: (rev: number, when: string) => `Revision ${rev}, ${when}`,
    changes: "Recent proposed changes",
    change: {
      incomplete: "Evaluation incomplete",
      passed: "Evaluations passed",
      regressed: "Regression requires an override",
    },
    regression: "Regression",
    override: (reason: string) => `Override: ${reason}`,
  },
  agentStats: {
    label: "Last 24 hours",
    runs: "Runs, last 24 h",
    success: "Success rate",
    median: "Median time",
    alerts: "Open alerts",
    suites: "Eval suites",
    none: "—",
    noRuns: "No runs in the last 24 hours",
    noEnded: "No run has finished in the last 24 hours",
    successOf: (completed: number, ended: number) =>
      `${completed} of ${ended} finished ${ended === 1 ? "run" : "runs"} completed`,
    medianOf: "Half of the last 24 hours' runs took less than this",
    alertsOf: "Alerts about this agent that nobody has acknowledged",
    suitesOf: "Eval suites that test this agent",
  },
  evalSchedule: {
    label: "Schedule",
    edit: "Schedule",
    editFor: (suite: string) => `Schedule for ${suite}`,
    presets: {
      off: "Off",
      hourly: "Hourly",
      six: "Every 6 hours",
      daily: "Daily",
      weekly: "Weekly",
      custom: "Custom",
    },
    hours: "Every (hours)",
    hoursHint: "From 1 to 720 hours. Halves and quarters are fine.",
    invalid: "A schedule runs from every hour to every 30 days.",
    actsFor: (name: string) => `Runs as ${name}, who saved it last.`,
    runsAs: (name: string) => `runs as ${name}`,
    actsForYou: "Saving makes it run as you.",
    save: "Save Schedule",
    cancel: "Cancel",
    saved: "Schedule saved",
    failed: "The schedule could not be saved.",
    off: "Not scheduled",
    set: "Set Schedule",
    every: (seconds: number) => {
      const hours = seconds / 3600;
      if (seconds === 3600) return "Every hour";
      if (seconds === 86_400) return "Every day";
      if (seconds === 604_800) return "Every week";
      if (seconds % 86_400 === 0) return `Every ${seconds / 86_400} days`;
      if (Number.isInteger(hours)) return `Every ${hours} hours`;
      return `Every ${Math.round(seconds / 60)} minutes`;
    },
    next: (when: string) => `next ${when}`,
    dueNow: "next within a minute",
    afterCurrent: "next after the current run",
    last: (when: string) => `last run ${when}`,
    never: "not run yet",
  },
  status: {
    queued: "Queued",
    working: "Working",
    waiting: "Needs your input",
    done: "Done",
    failed: "Failed",
    stopped: "Stopped",
  },
  tone: { ok: "Done", warn: "Warning", bad: "Error", info: "Note", neutral: "Note" },
  ask: "Ask",
  alwaysAllow: (tool: string) => `Always Allow ${tool}`,
  askedBy: (by: string, time: string) => `${by} asked | ${time}`,
  notYours: "Only the person who started this can approve it. You can still ask or stop it.",
  batchTitle: (n: number) => `${n} actions need your approval`,
  /** Calls left out of a batch's list because it cannot show all of their values. */
  batchAlone: (n: number) =>
    n === 1
      ? "1 more action has a long value. Review it on its own below."
      : `${n} more actions have long values. Review each on its own below.`,
  approveSelected: "Approve Selected",
  /** A batch's Decline of the ticked calls; the console shows it as "Decline 2 of 3". */
  declineSelected: "Decline Selected",
  denyAll: "Cancel All",
  /**
   * What a person is told when a batch of approvals did not all go as they
   * asked: how many were answered, then each call that was not, and why.
   */
  batchAnswers: {
    approved: (n: number, of: number) => `Approved ${n} of ${of}.`,
    declined: (n: number, of: number) => `Declined ${n} of ${of}.`,
    settled: (call: string, what: string) => `${call} was already ${what}.`,
    approvedBy: (by: string) => `approved by ${by}`,
    declinedBy: (by: string) => `declined by ${by}`,
    timedOut: "timed out",
    cancelled: "cancelled",
    refused: (call: string, why: string) => `${call} was not answered: ${why}.`,
    gone: (call: string) => `${call} no longer waits for an answer.`,
    failed: (call: string) => `${call} could not be answered. Try again.`,
    /** A call the person's view no longer names. */
    aCall: "A call",
    noneChosen: "No calls were chosen, so nothing was answered.",
    /** A batch action pressed somewhere other than the message that lists its calls. */
    fromMessage: "Answer several calls at once from the message that lists them.",
  },
  /**
   * Slack's own blocks for what waits on a person (renderslack `native.tsx`):
   * an approval as a card, several as a carousel, an alert as a card and a
   * question as a container.
   */
  slackBlocks: {
    /** Under a value Slack cut to fit: what was cut, and where to read all of it. */
    valueCut: (label: string, url?: string) =>
      url
        ? `\`${label}\` is cut to fit Slack. [Read all of it in the console](${url}).`
        : `\`${label}\` is cut to fit Slack. Open the run in the console to read all of it.`,
    openSession: "Open Session",
    open: "Open",
    resolve: "Resolve",
    /** An alert's priority, in words, beside its level. */
    priority: { urgent: "Urgent", normal: "Normal priority", resolved: "Resolved" },
    resolvedBy: (by: string, time: string) => `Resolved by ${by} | ${time}`,
    /** The field under a question's options for an answer of the reader's own. */
    other: "Something else",
    /** Ask a Question on an approval card, short so no button on the card is cut. */
    ask: "Ask",
    /** A question's title, one line: the question itself is the first block under it. */
    questionTitle: { open: "Input needed", settled: "Question" },
    /** An approval card's title, one line: the call itself leads the body. */
    approvalTitle: {
      pending: "Approval needed",
      limit: "Limit reached",
      asked: "Question asked",
      approved: "Approved",
      declined: "Not run",
    },
    otherPlaceholder: "Type an answer, then press Enter",
  },
  unsure: "I'm Not Sure",
  unsureBy: (by: string, time: string) => `${by} wasn't sure | ${time}`,
  stopPhase: {
    requested: "Stopping. Other viewers may still see it finish.",
    acknowledged: "Stop requested. Waiting for the agent to confirm.",
    failed: "Stopped here, but the agent didn't confirm. It may still finish elsewhere.",
    confirmed: "Stopped. You can pick up where it left off.",
  },
  resume: "Resume",
  handoff: (to: string) => `Switched to ${to}`,
  /**
   * Where a row can't look different, the words say another agent did it: its
   * name, then the step's own title when it has one that is not just the name.
   */
  delegated: (name: string, title: string) =>
    !title.trim() || title.trim().toLowerCase() === name.trim().toLowerCase()
      ? name
      : `${name}: ${title}`,
  subagent: (name: string, steps?: number, tokens?: number) =>
    [name, steps ? `${steps} steps` : null, tokens ? `${Math.round(tokens / 1000)}k tokens` : null]
      .filter(Boolean)
      .join(" | "),
  cantRetry: "This turn can't be retried. Send a new message instead.",
  /** A turn that acted for a person is theirs to retry, and the reader is not them. */
  retryOnlyTheirs: "Only the person this turn acted for can retry it.",
  compacting: "Compacting the conversation to stay within context",
  compacted: (saved: string) => `Compacted the conversation, freed ${saved} tokens`,
  compactFailed: (reason: string) => `Couldn't compact: ${reason}`,
  contextNearlyFull: (pct: number) => `Context is ${pct}% full`,
  compactNow: "Compact Now",
  startFresh: "Start Fresh",
  decline: "Decline",
  approveAll: (n: number) => `Approve All (${n})`,
  moreOptions: "More options",
  inbox: "Inbox",
  /** A page's menu of its other actions, beside its one primary action. */
  more: "More",
  /** The second step of an action that cannot be undone. */
  confirm: {
    ask: (what: string) => `Delete ${what}? This cannot be undone.`,
    keep: "Keep It",
  },
  inboxCount: (n: number) => (n === 0 ? "Nothing needs you" : `${n} need${n === 1 ? "s" : ""} you`),
  needsYou: "Needs you",
  alerts: "System alerts",
  failures: "Failed runs",
  resolved: "Done",
  openConversation: "Open Conversation",
  /**
   * The link a Slack answer ends with, to its conversation: an arrow pointing
   * up and right, held to text (U+FE0E) so it is not drawn as an emoji. Slack
   * gives a link no label of its own, so this is also what a screen reader says.
   */
  repositoryGuidance: (files: string[], repository: string, ref: string) =>
    `Followed ${files.join(", ")} from ${repository}@${ref}`,
  conversationLink: "↗︎",
  /** What a run used, shown on request to the one person who asked. */
  /** The console's pickers (`Menu`, `Picker`): the trigger with nothing chosen, the filter, and no match. */
  picker: {
    choose: "Choose",
    filter: "Filter",
    find: "Find",
    findIn: (label: string) => `Find: ${label}`,
    nothingMatches: "Nothing matches.",
  },
  runDetails: {
    title: "Run details",
    agent: "Agent",
    model: "Model",
    input: "Input tokens",
    output: "Output tokens",
    withCached: (tokens: string, cached: string) => `${tokens} (${cached} from cache)`,
    cost: "Cost",
    atLeast: (amount: string) => `At least ${amount}`,
    notPriced: "Not priced",
    elapsed: "Elapsed",
    none: "This run recorded no model usage.",
    onlyYou: "Only you can see this.",
    notConnected:
      "Run details are shown only to people whose Slack account is connected to this workspace. Ask an admin to connect yours.",
    /** The same, where people link their own Slack account. */
    notLinked:
      "Run details are shown only to people whose Slack account is linked to this workspace. Link yours under Settings, Connected accounts.",
    notReadable: "You do not have access to this run's details.",
    unavailable: "Run details could not be read. Try again in a moment.",
  },
  dismiss: "Dismiss",
  snooze: "Snooze 1 Hour",
  from: (label: string) => `From ${label}`,
  acknowledge: "Acknowledge",
  openRule: "Open Rule",
  openSource: (label: string) => `Open ${label}`,
  reply: "Reply",
  send: "Send",
  keepSelected: "Keep Selected",
  discardAll: "Discard All",
  publish: "Publish",
  discardDraft: "Discard Draft",
  /** Above an agent's draft: who wrote it and where publishing posts it. */
  draftTitle: (agent: string, project: string) =>
    `${agent} wrote this for ${project}. Publishing posts it there, from ${agent}.`,
  memoryTitle: (n: number) => `${n} thing${n === 1 ? "" : "s"} to remember`,
  allowOnce: "Allow This Run",
  raiseTo: (amount: string) => `Raise to ${amount}`,
  budgetTitle: "Limit reached",
  budgetBody: (used: string, limit: string, period?: string, needs?: string) =>
    `${used} of ${limit} used${period ? ` this ${period}` : ""}.${needs ? ` This run needs ${needs} more.` : ""}`,
  noPermission: "You can read this, but you don't have permission to act on it.",
  inboxActionUnavailable: "This inbox item is unavailable in Slack. Open your Humagen inbox.",
  inboxActionFailed: "The inbox item could not be updated. Try again.",
  openConnections: "Open Connections",
  openAlerts: "Open Alerts",
  connectionSettingsHint: "Open Settings → Connections in Humagen.",
  connectionAlertClosed: (title: string) => `${title} · Alert closed`,
  /**
   * What a person sees in place of the console when they are signed in and no
   * rule grants them a role: the product's name, one line, and the way out.
   */
  splash: {
    /**
     * The line under the name, for a person who is here before they have a
     * place: it says so, and says who gives them one. A deployment that has
     * more to promise says its own, as "splash.soon" in branding.copy.
     */
    soon: "You’re signed in. A workspace admin needs to grant you access.",
    signOut: "Sign Out",
    signIn: "Sign In",
    /** In place of the console when the server cannot be reached, with a way to try again. */
    unreachable: "The platform is not reachable. Check your connection, then try again.",
    tryAgain: "Try Again",
    /** Why a sign-in did not finish, on the sign-in card, by the reason the server gives. */
    problems: {
      elsewhere: "This sign-in started in another browser or tab. Sign in again here.",
      expired: "This sign-in took too long and expired. Sign in again.",
      refused: "Your identity provider did not sign you in.",
      unverified: "This sign-in could not be verified. Sign in again.",
      tailnet: "Open this page from your own device on the tailnet.",
      iap: "Open this page at its own address, where Google signs you in.",
      unavailable: "Sign-in is unavailable right now. Try again in a moment.",
      unknown: "This sign-in did not finish. Sign in again.",
    },
  },
  /** A page of the console whose code could not be read, as after an update or without a network. */
  pageLoad: {
    title: "This page did not load",
    failed: "This page could not be loaded. Check your connection, then try again.",
    /** Under the title, which already says the page did not load: only what to do. */
    hint: "Check your connection, then try again.",
    /** Something that opens over the page, such as search, whose code could not be read. */
    partFailed: "That could not be opened. Check your connection, then try again.",
  },
  mailbox: {
    /** How many are open, beside the Inbox's title. */
    openCount: (n: number) => `${n} open`,
    empty: "Nothing here",
    emptyHint: "Approvals, questions, alerts and new artifacts arrive here, and are handled here.",
    emptyOpen: "You're all caught up",
    emptyOpenHint: "Nothing is waiting on you. New approvals, alerts and artifacts land here.",
    pick: "Select a notification",
    pickHint: "Decisions come first, then updates.",
    back: "Back",
    needsYou: "Needs you",
    /** The inbox's announcements, by the name Home gives them. */
    updates: "What's new",
    snooze: "Snooze",
    snoozeTitle: "Hide until tomorrow morning",
    about: "About",
    messages: "Messages",
    reading: "Message",
    technicalDetails: "Technical Details",
    unread: "Unread",
    readOnly: "Nothing to decide. Dismiss it when you're done.",
    noRenderer: (name: string) => `This message has a ${name} part that this surface can't show.`,
  },
  /** How a settled part reads: "Acknowledged by Dana · 3:04 PM". */
  outcome: (outcome: string, by: string, time: string, detail?: string) =>
    [
      `${OUTCOMES[outcome] ?? outcome.charAt(0).toUpperCase() + outcome.slice(1)}${by ? ` by ${by}` : ""}`,
      detail,
      time,
    ]
      .filter(Boolean)
      .join(" | "),
  /** Said next to the kind tag, so urgency never rests on color. */
  severity: { bad: "Urgent", warn: "Warning" } as Partial<Record<string, string>>,
  /** Whose move it is: waiting on the reader, or done. The stored states keep their names. */
  show: { label: "Show", open: "Waiting", resolved: "Done", all: "All" },
  /**
   * An alert, by whose move it is: waiting on the person, put off for an hour,
   * or done. The API and the address keep open, snoozed and resolved.
   */
  attention: {
    /**
     * The Alerts page's tabs: what waits on the reader, the mailbox of results,
     * files and mentions (its unread count stays on its tab), and the rules.
     */
    tabs: { label: "Alerts sections", open: "Alerts", updates: "Updates", watching: "Watching" },
    stateLabel: "Alert state",
    states: { open: "Waiting", snoozed: "Snoozed", resolved: "Done" } as Record<
      "open" | "snoozed" | "resolved",
      string
    >,
    empty: {
      open: "Nothing is waiting on you.",
      snoozed: "Nothing is snoozed.",
      resolved: "Nothing is done yet.",
    } as Record<"open" | "snoozed" | "resolved", string>,
    reviewApproval: "Review Approval",
    /** An alert's own actions: go to where it came from, ask the agent about it, settle it. */
    view: "View",
    review: "Review",
    openReview: "Open Review",
    reviewing: "Opening…",
    reviewFailed: "The review could not be opened.",
    /** The menu that holds an alert's lesser actions, such as Snooze. */
    more: "More alert actions",
    markDone: "Mark Done",
    /** Open a settled alert again, from its menu: Undo is offered only for a moment. */
    reopen: "Reopen",
    markDoneNamed: (title: string) => `Mark ${title} done`,
    /** The child session that works on an alert, started by the agent it is about, by its shown name. */
    fixWith: (agent: string) => `Fix with ${agent}`,
    /** How many times the same alert was raised on one answer, drawn once. */
    count: (n: number) => `×${n}`,
    countLabel: (n: number) => `Raised ${n} times`,
    /** Above alerts about turns earlier than the ones loaded. */
    earlier: "Earlier in this session",
    /** The session header's way to the first alert still waiting. */
    jump: (n: number) => (n === 1 ? "Go to the open alert" : `Go to the first of ${n} open alerts`),
    /** What an alert's card in a session opens, by the alert's action. */
    open: {
      answer: "Open Question",
      approve: "Review Approval",
      retry: "Review Failed Answer",
      reconnect: "Open Connections",
      session: "Open Session",
    },
    /** The alerts table: its name, its column headings and what its header says once rows are ticked. */
    table: {
      label: "Alerts",
      selectAll: "Select all alerts",
      selected: (n: number) => `${n} selected`,
      alert: "Alert",
      source: "Source",
      priority: "Priority",
      when: "When",
    },
    markSelectedDone: "Mark Selected Done",
    snooze: "Snooze 1h",
    snoozeSelected: "Snooze Selected for 1 Hour",
    doneWhen: (condition: string) => `Done when: ${condition}`,
    updated: (n: number) => `Updated ${n} ${n === 1 ? "alert" : "alerts"}.`,
    /**
     * What the rules, or the workspace's triage agent, suggest about an alert:
     * shown on its row and opened under it. A suggestion only; it settles nothing.
     */
    triage: {
      label: "Suggested triage",
      show: (title: string) => `Show suggested triage for ${title}`,
      severity: { info: "Info", warning: "Warning", critical: "Critical" } as Record<
        "info" | "warning" | "critical",
        string
      >,
      by: (agent?: string) => (agent ? `Suggested by ${agent}` : "Suggested by the rules"),
      pending: (agent: string) =>
        `${agent} is looking at it. The rules' suggestion shows until then.`,
      cause: "Probable cause",
      next: "Next step",
      related: "Related alerts",
      /** The workspace setting that chooses the triage agent. */
      setting: "Triage agent",
      settingDescription:
        "When an alert opens, this agent is asked for a probable cause, a severity, a next step and related alerts. It only suggests: it never resolves or changes an alert. With none, the rules suggest them.",
      none: "None, the rules suggest",
      /** Sets the alert's priority to the one the triage's severity suggests. */
      usePriority: "Use This Priority",
      /** Says the triage is wrong; an agent's waits in its Evals review. */
      notRight: "Not Right",
      applied: (priority: string) => `Its priority is in use: ${priority}.`,
      wrong: "Marked not right.",
      judgeFailed: "That could not be saved. Try again.",
    },
  },
  /** A text file attached to a message, shown as a card that opens it. */
  attachedDocument: {
    open: (name: string) => `Open ${name}`,
    download: "Download",
    kind: (markdown: boolean) => (markdown ? "Document" : "Text file"),
    unavailable: "The file could not be opened.",
    truncated: "Only the start of this file is shown.",
    close: "Close",
  },
  /** The Artifacts page: what agents published, and tiles that start a new one. */
  artifactsPage: {
    makeNew: "Make something new",
    unavailable: "Artifact unavailable",
    returnToList: "Back to Artifacts",
    openFailed: "The artifact could not be opened.",
    /** One per file an agent writes natively. `ask` is the request the chat bar starts with. */
    starters: [
      {
        label: "Document",
        format: ".odt",
        ask: "Create an editable document (.odt) about ",
      },
      {
        label: "Slides",
        format: ".odp",
        ask: "Create an editable slide deck (.odp) about ",
      },
      {
        label: "Sheet",
        format: ".ods",
        ask: "Create an editable spreadsheet (.ods) of ",
      },
      { label: "Report", format: "PDF", ask: "Create a PDF report about " },
    ],
  },
  /** Plugins, in your settings: what you add for your own work. Apps are the workspace's, on a page of their own. */
  plugins: {
    title: "Plugins",
    lede: "What this workspace offers for your own work. What you add is yours alone: it is used when you ask directly, and an agent uses only what is set on that agent.",
    /** The two views of the page: everything this deployment offers, and what you have added. */
    view: "Plugins shown",
    catalog: "Catalog",
    installed: "Installed",
    search: "Search plugins",
    noMatch: "No plugin matches that search.",
    noneInstalled: "You have not added any plugins yet. Add one from the catalog.",
    mcps: "MCPs",
    googleSignInFailed:
      "Google did not verify a fresh sign-in. Sign out of Google in this browser. Then choose Connect and sign in to the same Google account.",
    /** Who you are on GitHub and Slack, linked by signing in there. */
    accounts: {
      title: "Connected accounts",
      lede: "Who you are on GitHub and in Slack.",
      connect: "Connect",
      disconnect: "Disconnect",
      notConnected: "Not connected",
      /**
       * On the GitHub row, when the policy does not grant your own account
       * runs:write: a linked account acts only within that role.
       */
      needsGrant:
        "Asking on GitHub needs runs:write granted to your own account, not only to a group. Once linked, you cannot ask there until an administrator grants it.",
      /** On a GitHub or Slack app: who linked an account there. */
      linkedPeople: "Linked people",
      unlinkFailed: "The account could not be disconnected.",
    },
    /** The shelves MCPs sit on. */
    families: {
      google: {
        title: "Google Workspace",
        lede: "Mail, calendar and files in your Google account.",
      },
      work: {
        title: "Work tools",
        lede: "Notes, issues and meetings from the tools your team uses.",
      },
      yours: { title: "Added by you", lede: "MCPs you added by address or key." },
    } as Record<"google" | "work" | "yours", { title: string; lede: string }>,
    /** One line on what each offered MCP does, by its id. */
    about: {
      notion: "Search, read and update pages in your Notion workspace.",
      linear: "Find, create and update issues and projects.",
      granola: "Read your meeting notes and transcripts.",
      atlassian: "Search and update Jira and Confluence.",
      gmail: "Search, read, draft and send email.",
      "google-calendar": "Check availability and schedule events.",
      "google-drive": "Search, upload and share files.",
      "google-docs": "Read, draft and edit documents.",
      "google-sheets": "Read, write and format spreadsheets.",
      "google-slides": "Read, edit and export presentations.",
    } as Record<string, string | undefined>,
    skills: "Skills",
    skillsLede: "Your personal skills.",
    manageSkills: "Manage Skills",
    noSkills: "No personal skills yet",
    noSkillsHint:
      "A skill teaches the assistant how you do a task. Create one, or import a folder, in Manage Skills.",
    /** The page's tabs: the kinds of plugin. */
    kinds: "Kinds of plugin",
    apps: {
      title: "Apps",
      lede: "Installed once for the workspace by an administrator. Everyone in the workspace can then use them.",
    },
  },
  /** The tag every message carries, in the list and above its parts. */
  partKind: {
    text: "Note",
    approval: "Approval",
    choice: "Question",
    reply: "Reply",
    memory: "Memory",
    budget: "Limit",
    alert: "Alert",
    failure: "Failed run",
    reference: "Reference",
    artifact: "Artifact",
    draft: "Draft",
    custom: "Message",
  },
  /** What each message template is called, in the list and above its parts. */
  template: {
    alert: "Alert",
    approval: "Approval",
    question: "Question",
    failure: "Failed run",
    memory: "Memory",
    limit: "Limit",
    artifact: "Artifact",
    result: "Result",
    note: "Note",
    mention: "Mention",
    announcement: "Announcement",
  },
  /** Announcements: news posted in a project's inbox, read under What's new. */
  announcements: {
    post: "Post Announcement",
    withdraw: "Withdraw",
    hideForMe: "Hide for Me",
    showForMe: "Show for Me",
    /** A row the reader hid for themselves, where others' rows say Dismissed. */
    hidden: "Hidden",
    hiddenForYou: "Hidden for you. Others still see it.",
    snoozedForYou: "Snoozed for you. Others still see it.",
    withdrawn: "Withdrawn for everyone.",
    /** Under an open announcement, whose button is Hide for Me. */
    readOnly: "Nothing to decide. Hide it when you're done. Others still see it.",
    /** A project's inbox with nothing open for the reader. */
    emptyOpenHint: "New announcements land here. What you hid is under Done.",
    includeSubProjects: "Include Sub-projects",
    postedIn: (project: string) => `Posted in ${project}`,
    withdrawnBy: (who: string) => `Withdrawn by ${who}`,
    mute: "Mute Project",
    unmute: "Unmute Project",
    muted: "Muted. Its announcements stay out of your inbox and stay in the project's.",
    /** Beside Mute Project, when the change could not be saved, or the preferences it is saved with could not be read. */
    muteFailed: "Could not mute. Try again.",
    unmuteFailed: "Could not unmute. Try again.",
    rootNotMuted: "The workspace's announcements are for everyone, so they can't be muted.",
    tooMany: (n: number) => `At most ${n} announcements a day are posted here. Try again tomorrow.`,
    /**
     * What an announcement says once it was withdrawn, where it was posted:
     * the first turn of a thread a reply to it started, and its post in a
     * Slack channel.
     */
    seedWithdrawn: "This announcement was withdrawn.",
    /** In Slack, to someone replying under an announcement that was withdrawn. */
    replyGone: "This announcement was withdrawn, so a reply to it starts nothing.",
  },
  /** A project or conversation pin. Said beside its pin when preferences could not be read or saved. */
  pins: {
    pinProject: "Pin Project",
    unpinProject: "Unpin Project",
    pinFailed: "Could not pin. Try again.",
    unpinFailed: "Could not unpin. Try again.",
  },
  deletions: {
    title: "Deletion queue",
    hint: "Archived conversations are deleted only when you approve. Each is due 30 days after it is archived, or at once when someone asks to delete it.",
    denied: "Only an admin approves deletions.",
    loadFailed: "The deletion queue could not be loaded.",
    deleteFailed: "Could not delete. Try again.",
    restoreFailed: "Could not restore. Try again.",
    untitled: "Untitled conversation",
    requested: "Delete requested",
    archived: "Archived",
    by: (name: string, date: string) => `by ${name} on ${date}`,
    due: (date: string) => `Due ${date}`,
    messages: (count: number) => `${count} message${count === 1 ? "" : "s"}`,
    restore: "Restore",
    approve: "Approve Deletion",
    available: (date: string) => `Can be approved from ${date}`,
    empty: "Nothing is archived.",
    waiting: (count: number) => `Waiting on you (${count})`,
    notDue: "Nothing is due.",
    archivedCount: (count: number) => `Archived, not yet due (${count})`,
  },
  sidebar: {
    /** Recents older than yesterday. */
    earlier: "Earlier",
    pinned: "Pinned",
    you: "You",
    agents: (names: string[]) => `Agents: ${names.join(", ")}`,
    people: (names: string[]) => `People: ${names.join(", ")}`,
    peopleCount: (count: number) => `${count} people`,
    moreParticipants: (count: number) => `+${count}`,
    pinProject: (title: string, pinned: boolean) => `${pinned ? "Unpin" : "Pin"} project ${title}`,
    dismiss: "Dismiss navigation",
    /** A section's name on the icon rail, where its count is not shown as text. */
    needYou: (label: string, count: number) => `${label}, ${count} need you`,
    /** Said after a section's label and count, which the open sidebar shows. */
    needYouSuffix: "need you",
    /** The conversation list's views, chosen from its filter menu. */
    view: "View",
    recents: "Recents",
    projects: "Projects",
    archived: "Archived",
    noConversations: "No conversations",
    noArchived: "Nothing archived. Archive a conversation from its menu to put it away.",
    seeAll: (count: number) => `See All (${count})`,
    showFewer: "Show Fewer",
    pin: (title: string, pinned: boolean) => `${pinned ? "Unpin" : "Pin"} ${title}`,
    archive: (title: string, archived: boolean) => `${archived ? "Unarchive" : "Archive"} ${title}`,
    archivedNote: "Archived for you. Others still see it.",
    unarchivedNote: "Back in your conversations.",
    archiveFailed: "Could not archive. Try again.",
    unarchiveFailed: "Could not bring it back. Try again.",
    undo: "Undo",
    /** What a row's state mark says, for a screen reader and the mark's tooltip. */
    standing: {
      needs: "Needs you",
      running: "Running",
      failed: "A reply failed",
      unread: "Unread",
    },
    /** Where a session started, said by its row's leading mark and to a screen reader. */
    sources: {
      console: "Started in the console",
      slack: "From a Slack thread",
      slack_dm: "From a Slack DM",
      github: "From GitHub",
      scheduled: "From a schedule",
      assignment: "From an assignment",
    },
    /** Where a session started, short, on the row's second line beside its time. */
    sourceShort: {
      console: "Console",
      slack: "Slack",
      slack_dm: "Slack DM",
      github: "GitHub",
      scheduled: "Schedule",
      assignment: "Assignment",
    },
    /** The sidebar badge's details for a tooltip and assistive technology (DES-054). */
    state: {
      waitingYou: (what: string, kind?: "approval" | "question") =>
        !what
          ? "Waiting for you"
          : kind === "approval"
            ? `Waiting for you: approve ${what}`
            : `Waiting for you: ${what}`,
      waitingOther: (what: string, kind?: "approval" | "question") =>
        !what
          ? "Waiting for someone"
          : kind === "approval"
            ? `Waiting for approval: ${what}`
            : `Waiting for an answer: ${what}`,
      /**
       * It waits on a person and the listing could not tell whether that is
       * the reader (waiting_unknown): said without naming whom, never as
       * someone else.
       */
      waitingUnknown: (what: string, kind?: "approval" | "question") =>
        !what ? "Waiting" : kind === "approval" ? `Waiting: approve ${what}` : `Waiting: ${what}`,
      failed: (reason: string) => (reason ? `Failed: ${reason}` : "Failed"),
      working: "Working",
      alert: (title: string) => `Alert: ${title}`,
      unread: "Unread",
    },
    /** The sections of the sidebar's list, each with its count. */
    participated: "Participated",
    recent: "Recent",
    /** A count of sessions when more are left to load. */
    countMore: (count: number) => `${count}+`,
    /** The list's views, in its filter menu. */
    views: {
      flat: "Recent",
      recents: "By day",
      projects: "By project",
    },
    /** The handle on the sidebar's edge. */
    resize: "Resize sidebar",
    /** An open alert on a session, by how urgent it is. */
    alert: {
      urgent: "Urgent alert",
      normal: "Alert",
      low: "Low priority alert",
    },
    /** How long ago a conversation moved, from its row's age: "now", "5h", "2d". */
    movedAgo: (age: string) => (age === "now" ? "Just now" : `${age} ago`),
    /** A one-time tip, until the person dismisses it. */
    searchTip: {
      title: "Search across conversations",
      body: "Find any conversation, project or page by what it says.",
      open: "Search",
      dismiss: "Dismiss",
    },
  },
  /** A conversation's approval mode, under the composer's + menu (DES-057, DES-079). */
  approvals: {
    /** The menu's heading, and the control's name for assistive technology. */
    label: "Approval mode",
    /** The question over the menu's rows. */
    question: "For this session",
    title: "Approvals",
    /** The two modes, each with the one line its menu row says. The API calls Manual "ask". */
    ask: "Manual",
    askHint: "The agent or tool sends approval requests to you or its designated reviewers.",
    auto: "Auto",
    autoHint: "The approval agent handles eligible requests and escalates when unsure.",
    autoFor: (name: string) => `Auto, chosen by ${name}`,
    /** Under the menu's rows, when someone else set the session's mode. */
    chosenBy: (name: string) => `Chosen by ${name}.`,
    waiting: "No approval agent is available. Requests still go to the designated reviewers.",
    failed: "Could not change the approval mode. Try again.",
    /** In the menu of an approval waiting in a Slack thread: sets the conversation, not the call. */
    letAgentDecide: "Set this thread to Auto",
    /** Under the note that the thread is set to Auto, to set it back. */
    switchToAsk: "Switch to Manual",
    /** Under the note that the thread is set to Manual, to set it to Auto again. */
    switchToAuto: "Switch to Auto",
    /** What changed in the thread, said where everyone in it reads it. */
    nowAuto: (who: string) =>
      `${who} set this thread to Auto. The approval agent now approves gated actions and answers questions the thread already settles, as ${who} could, and asks a person when unsure. An action already waiting still waits for a person.`,
    nowAsk: (who: string) =>
      `${who} set this thread to Manual. A person approves every gated action again.`,
  },
  /**
   * Who answers a session's messages that tag no agent, with a menu of the
   * three modes, a one-message escape and a
   * handoff to another agent (DES-093).
   */
  whoAnswers: {
    /** The control's name for assistive technology, and the menu's heading. */
    label: "Who answers",
    /** The question over the menu's rows. */
    question: "Who answers messages that tag no agent?",
    /** The current value of the Who answers row, in each mode. */
    agent: (agent: string) => `@${agent} answers`,
    decide: "Agents decide",
    named: "Only when named",
    /** The menu's rows and the one line each says. */
    agentRow: (agent: string) => `@${agent}`,
    agentHint: "The session's agent answers every message that tags no agent.",
    decideRow: "Agents decide",
    decideHint: "Agents that fit a message take it.",
    decideSearch: "No router is set up here, so search picks the best match.",
    /** Under Agents decide, for someone who may not choose it. */
    decideNotYours: "Only whoever started this session, or an owner of its project, chooses this.",
    namedRow: "Only when named",
    namedHint: "No agent answers until you @ one. People talk freely.",
    /** Under the row of the mode the session takes when nobody chooses one. */
    byDefault: "The default for this session.",
    /** The one-message escape, and what the text under the composer says while it is on. */
    postOnly: "Post the next message only",
    cancelPostOnly: "Cancel Post Only",
    postOnlyHint: "No agent answers it, unless it tags one.",
    postOnlyOn: "Next message: posted only",
    /**
     * The handoff under Who coordinates: Hand Off opens a menu of the agents
     * it may go to, picking one asks the question, and its Hand Off sends.
     */
    handOff: "Hand Off",
    /** The Hand Off control's and its menu's name for assistive technology. */
    handOffLabel: "Hand off this session",
    handOffFilter: "Filter by name or @handle",
    /** The menu's groups: the session's own agents first, then everyone else. */
    inSession: "In this session",
    otherAgents: "Other agents",
    /** Why an agent in this session is offered first, under its name. */
    previousCoordinator: "Previous coordinator",
    specialist: "Specialist",
    /** The question a pick asks, and what it changes. */
    handOffAsk: (agent: string) => `Hand to ${agent}?`,
    handOffWhat: "It answers untagged messages from now on. Earlier replies keep their agent.",
    /** The question's Hand Off, by its full name, and the same while it is sent. */
    handOffTo: (agent: string) => `Hand off to ${agent}`,
    handingOff: "Handing Off…",
    handingOffTo: (agent: string) => `Handing off to ${agent}`,
    /** Said once the server has the session with the agent it went to. */
    handedTo: (agent: string) => `Handed to ${agent}.`,
    /** Right after a handoff: one press hands the session back. */
    handBack: "Hand Back",
    handBackTo: (agent: string) => `Hand back to ${agent}`,
    handingBack: "Handing Back…",
    handingBackTo: (agent: string) => `Handing back to ${agent}`,
    handOffNone: "No other agent can coordinate this session.",
    handOffUnread: "Could not load the agents this session can go to.",
    failed: "Could not change who answers. Try again.",
    /**
     * A failed handoff, once the session read again says who still
     * coordinates: {agent}, the one placeholder it takes. A string, so a
     * workspace's branding.copy can still reword it.
     */
    handOffFailed: "The handoff did not go through, so {agent} still coordinates. Try again.",
    /** A failed handoff, once the session read again says another agent took it meanwhile. */
    handOffFailedMoved: (agent: string) =>
      `The handoff did not go through, and ${agent} coordinates now. Try again.`,
    /** A failed handoff the session could not be read again after. */
    handOffUnconfirmed: "The console could not confirm the handoff. Try again.",
    /** A handoff the server answered with another agent coordinating, handed on meanwhile. */
    coordinatesNow: (agent: string) => `${agent} coordinates this session now.`,
    /** The transcript's line for a handoff. */
    handedOff: (who: string, from: string, to: string) =>
      `${who} handed this session from @${from} to @${to}`,
    /** The transcript's line for a change of who answers. */
    changed: (who: string, to: string) =>
      `${who} set who answers to ${to === "agent" ? "the session's agent" : to === "decide" ? "Agents decide" : "Only when named"}`,
    /** Under a message nothing answered because it named no agent. */
    unanswered: "This session only runs named agents. Mention one to ask it.",
  },
  /** Over Home's chat bar: the person's own project, where a conversation in no project is filed (DES-057). */
  noProject: "No project",
  /**
   * The installed app: the prompt for a new version, which waits for the
   * person, and the screen shown when there is no network.
   */
  app: {
    updateReady: "A new version is ready.",
    updateHint: "Reload when you are at a good place to stop. Unsent text may be lost.",
    reload: "Reload",
    later: "Later",
    offlineTitle: "You are offline",
    offlineBody:
      "The console needs a connection to show your agents and conversations. Nothing is lost: your work is on the server.",
    offlineRetry: "Try Again",
    /** What a screen reader hears while the console loads, before its script has run. */
    loading: "Loading",
  },
  /** Who holds a role in a project, and what it lets them do. */
  roles: {
    viewer: "Viewer",
    member: "Member",
    owner: "Owner",
    everyone: "Everyone in the workspace",
    addPerson: "Add Person",
    nameOwners: "Name Owners",
    moveProject: "Move Project",
    archive: "Archive Project",
    unarchive: "Restore Project",
    ownerFrom: (project: string) => `Owner from ${project}`,
    everyoneOwns:
      "Everyone in the workspace owns this project. Name owners to narrow who can change it.",
    needOwner: (project: string) => `You need to own ${project}`,
    archived: "Archived. Nothing new can be added under it.",
  },
  /** A project's page: its tabs, its kinds in words, and what each tab says. */
  project: {
    tabs: {
      inbox: "Inbox",
      overview: "Overview",
      context: "Context",
      people: "People",
      limits: "Limits",
      history: "History",
    },
    /** A kind in words. A workspace's own kind shows its title. */
    kind: (kind: string, title?: string) =>
      kind === "company"
        ? "Company-wide"
        : kind === "team"
          ? "Team"
          : kind === "account"
            ? "Account"
            : (title ?? kind),
    in: (parent: string) => `in ${parent}`,
    /** The caller's role, in words: "You own it". */
    yourRole: (role: string) =>
      role === "owner"
        ? "You own it"
        : role === "member"
          ? "You are a member"
          : role === "viewer"
            ? "You can view it"
            : "",
    allProjects: "All projects",
    newSubProject: "New Sub-project",
    newTask: "New Conversation",
    deleteProject: "Delete Project",
    move: "Move",
    moveUnder: "Move under",
    topLevel: "The top level",
    subProjects: "Sub-projects",
    noSubProjects: "No sub-projects yet.",
    instructions: "Instructions",
    instructionsHint:
      "Sent to every agent answering here and below, after the instructions of the projects above.",
    noInstructions: "No instructions of its own.",
    saveInstructions: "Save Instructions",
    proposeHint: "Your note is a proposal. The project's owners keep or discard it in their inbox.",
    members: "Members",
    ownersAbove: "Owners from above",
    /** The project above that an owner entry is on, when it is the workspace. */
    theWorkspace: "the workspace",
    remove: "Remove",
    who: "Who",
    whoHint: "A name, email address or @handle, or role:<name> for everyone who holds a role.",
    /** The people in the directory whose name or handle holds what is typed in Who. */
    whoFound: "People who match",
    /** A person in that list: "Add Ana Lima (@ana)". */
    addOne: (name: string, handle: string) => `Add ${name} (@${handle})`,
    /** An announcement the server refused for no reason it gave. */
    postFailed: "The announcement could not be posted.",
    role: "Role",
    saveMembers: "Save Members",
    everyoneNeeded: "Everyone is at least a member of a company-wide project.",
    /** A project with no entry for everyone. */
    membersOnly:
      "Members only. Only the people listed and the owners above see it and what it holds.",
    /** The nudge on an account everyone can see. */
    visibleToEveryone: (project: string) =>
      `${project} is visible to everyone. Make it members only?`,
    makeMembersOnly: "Make Members Only",
    /** A project under one everyone owns, which therefore cannot be members only. */
    everyoneOwnsAbove: (project: string) =>
      `Everyone owns ${project}, so everyone sees this project too. To make it members only, name owners for ${project} first.`,
    limitFrom: (project: string) => `${project}'s limit also applies here.`,
    workspaceLimit: "The workspace's own limit applies here too.",
    /** A Limits tab the reader can only read: who may change it. */
    limitsReadOnly: (above?: string) =>
      above
        ? `Only an admin can change these. An owner of ${above} can set a tighter one.`
        : "Only an admin can change these.",
    ownerLimit: "A tighter limit, as an owner above",
    ownerLimitHint:
      "It can only be tighter than every limit over this project. An admin's limit is changed under Settings.",
    period: "Each",
    maxRuns: "Most runs",
    setLimit: "Set Limit",
    removeLimit: "Remove Limit",
    what: {
      created: "Created",
      updated: "Changed",
      deleted: "Deleted",
      managed: "Taken over or let go by the platform file",
      moved: "Moved",
      archived: "Archived or restored",
      members: "Members changed",
      agents: "Agents changed",
      home: "An agent's home changed",
      experts: "Experts changed",
      knowledge: "Knowledge sources changed",
      context: "Corpora changed",
      skills: "Skills changed",
      channel: "A channel changed",
    } as Record<string, string>,
    noHistory: "Nothing has changed here yet.",
    older: "Show Older",
    subject: "Subject",
    text: "What to say",
    warning: "Mark as a warning",
    whoAnnounces: "Who may announce",
  },
  serviceStatus: {
    operational: "Operational",
    degraded: "Degraded",
    down: "Down",
    maintenance: "Maintenance",
    resolved: "Resolved",
  },
  started: (t: string) => `Started ${t}`,
  updated: (t: string) => `Updated ${t}`,
  affects: (list: string) => `Affects: ${list}`,
  statusPage: "Status page",
  reconnect: (service: string) => `Reconnect ${service}`,
  report: "Report Issue",
  retryIn: (seconds: number) =>
    `Try again in ${seconds < 90 ? `${seconds}s` : `${Math.round(seconds / 60)} min`}.`,
  credentialUnavailable:
    "The model credential is unavailable. Ask your workspace operator to check the provider configuration, then retry.",
  reference: (ref: string) => `Reference: ${ref}`,
  failure: {
    auth_required: (service = "A connected app") => `${service} needs a reconnect`,
    rate_limited: () => "Rate limited",
    unavailable: (service = "A service") => `${service} is unavailable`,
    timeout: () => "Timed out",
    tool_error: (service = "A tool") => `${service} failed`,
    forbidden: () => "Not allowed",
    internal: () => "Run failed",
  },
  /**
   * An answer the agent gave at its step limit, with its tools withheld: the
   * run completed, and the answer may leave out what it did not get to read.
   */
  stepLimit: {
    title: "Stopped at its step limit",
    body: "It ran out of steps and answered from what it had found so far, so the answer may be incomplete. Ask for less at once to get the rest.",
  },
  /**
   * A step in a guarded turn: what the model read was changed to fit the
   * data guard (media left out, or the conversation shortened). The step's
   * detail is the server's own sentence, with counts only.
   */
  guardFit: {
    shortened: "Shortened the conversation for the data guard",
    media: "Left out media for the data guard",
  },
  /**
   * A failed run in plain words: the title says what happened to the agent,
   * the body why and what to do. The runtime's own words wait behind Show details
   * (`conversation.toolLine.showDetails`, the words a failed step uses).
   */
  runFailure: {
    /** The agent, when the failure does not say which. */
    someone: "The agent",
    couldNotRun: (agent: string) => `${agent} could not run`,
    couldNotFinish: (agent: string) => `${agent} could not finish`,
    couldNotReply: (agent: string) => `${agent} could not send its answer`,
    because: {
      no_model_provider:
        "Its model provider is not enabled. An admin can turn it on in Settings > Model providers.",
      credential: "A sign-in or key it uses was refused. An admin can check its connections.",
      provider_credential:
        "Its model provider's key could not be read. An admin can check it in Settings > Model providers.",
      budget:
        "It reached its spending limit. An admin can raise the limit, then you can try again.",
      rate_limited: "A service it uses got too many requests. Wait a moment, then try again.",
      provider_rate_limited:
        "Its model provider got too many requests. Wait a moment, then try again.",
      permission_denied:
        "It does not have permission to do this. An admin can give it the access it needs.",
      timeout: "It ran out of time. Try again, or ask for less at once.",
      unavailable: "A service it needs did not answer. Try again shortly.",
      failed_steps:
        "Several steps in a row failed, so it stopped. Open the steps above to see why.",
      max_iterations:
        "It used every step it may take and could not answer from what it had. Ask for less at once, or ask an admin to raise its step limit.",
      output_limit:
        "Its answer was longer than its model can write in one go. Ask for less at once, or for it in parts.",
      undeliverable:
        "The app this conversation is in refused the answer. Check that the app is still connected, then try again.",
      max_attempts: "It failed on every try.",
      unknown: "It stopped on an error. Try again, or report it if it happens again.",
      data_guard: "The data guard withheld the request to its model provider.",
      provider_error: "Its model provider answered with an error.",
      provider_timeout: "Its model provider did not answer in time.",
      sandbox: "The sandbox it works in failed.",
      checkout: "A repository it works on could not be checked out.",
      refused_tool: "A tool it called refused the call.",
      missing_connection: "A connection it needs has not been made.",
    },
    /**
     * The first line of a failed turn, from its real error: what the cause
     * means, naming the provider, model or tool the error names.
     */
    line: {
      dataGuardSize:
        "The request is larger than the 64 KiB the data guard reads at once. Start a new conversation, or ask for less at once.",
      dataGuardFields:
        "The request has more separate parts than the 1,024 the data guard reads at once. Start a new conversation, or ask for less at once.",
      dataGuardTools:
        "The agent's instructions and tools leave the conversation too little room under the data guard's limit in this project. An admin can give the agent fewer tools.",
      dataGuardPolicy: (providers: string) =>
        `The data guard's policy kept the request from ${providers || "its model provider"}. The project may not allow that model, or the conversation holds something the policy keeps from it, such as a secret. An admin can check the project's guard policy.`,
      dataGuardUnreadable: (providers: string) =>
        `The data guard could not read the request to ${providers || "its model provider"}, so it held it back. It cannot inspect encoded data, such as long base64 text, or more than 1024 separate text fields. Start a new conversation without that content.`,
      dataGuardScope:
        "The data guard checks a request only within a project, and this conversation has none. Start it in a project.",
      dataGuardProjectChanged:
        "The conversation's project changed while the data guard was checking the request. Try again.",
      dataGuardTimeout: (providers: string) =>
        `The data guard did not finish checking the request to ${providers || "its model provider"} in time. Try again, or ask for less at once.`,
      dataGuard: (providers: string) =>
        `The data guard withheld the request to ${providers || "its model provider"}.`,
      dataGuardUnchecked: (providers: string) =>
        `The data guard could not check the request to ${providers || "its model provider"}, so it held it back. Try again shortly.`,
      noModel: (provider: string, model: string) =>
        `${provider || "Its model provider"} has no model named ${model}.`,
      providerError: (provider: string, status?: string) =>
        `${provider || "Its model provider"} answered with an error${status ? ` (${status})` : ""}.`,
      providerTimeout: (provider: string) =>
        `${provider || "Its model provider"} did not answer in time.`,
      refusedTool: (tool: string) =>
        tool ? `The ${tool} tool refused its call.` : "A tool it called refused the call.",
      missingConnection: (service?: string) =>
        service
          ? `${service} is not connected for the person it acts for.`
          : "A connection it needs has not been made.",
      /** An error no cause names, in its own words. */
      stoppedOn: (error: string) => `It stopped on an error: ${error.replace(/[.\s]+$/, "")}.`,
    },
  },
  /**
   * A failed turn as one callout in a conversation: the plain line, a line
   * of facts, Retry, and the rest in its ⋯ menu.
   */
  turnCallout: {
    tries: (n: number) => (n === 1 ? "1 try" : `${n} tries`),
    /** While the runtime tries again. `of` is the turn's budget, when known. */
    retrying: (attempt: number, of?: number) =>
      of ? `Retrying · ${attempt} of ${of}` : `Retrying · attempt ${attempt}`,
    /** Every try in the budget failed, and the record has not said the turn failed yet. */
    allTriesFailed: (n: number) => `All ${n} tries failed`,
    /** A person's Retry, before its first try has an answer. */
    retryingNow: "Retrying",
    /**
     * In the retry line while the try under way has said nothing yet: the
     * answer above is still the last failed try's, drawn quiet.
     */
    heldTry: (place: number) => `Above is what try ${place} said`,
    /** That failed try's words and steps, as assistive technology names them. */
    heldTryLabel: (place: number) => `What try ${place} said`,
    /** A turn that worked after some of its tries failed. */
    retried: (failed: number) =>
      failed === 1 ? "Failed once, then retried" : `Failed ${failed} times, then retried`,
    alert: { open: "Alert open", done: "Alert done", snoozed: "Alert snoozed" },
    details: "Details",
    showDetails: "Show Details",
    hideDetails: "Hide Details",
    tryLine: (attempt: number) => `Try ${attempt}`,
    /** What a try a later one replaced had said, under its error. Its quote's name for assistive technology. */
    trySaid: "What it said",
    /** Opens a failed try's words where they run past their first lines, and closes them again. */
    trySaidMore: "Show More",
    trySaidLess: "Show Less",
    /** The steps a replaced try took, each with how it ended. */
    trySteps: (steps: string) => `Steps: ${steps}`,
    tryStepState: {
      complete: "done",
      error: "failed",
      denied: "not allowed",
      unfinished: "no result",
    },
    copy: "Copy",
    copied: "Copied",
    retry: "Retry",
    more: "More actions for this failure",
    menu: {
      report: "Report Issue",
      reported: "Reported",
      copyDetails: "Copy Details",
      openRun: "Open Run",
      markDone: "Mark Alert Done",
      reopen: "Reopen Alert",
    },
    /** Who may retry, said in place of Retry to anyone else. */
    onlyPerson: (name: string) => `Only ${name} can retry this.`,
    onlyRunners: "Only people who may start runs can retry this.",
    report: {
      title: "Report Issue",
      note: "Note",
      notePlaceholder: "What were you trying to do? (optional)",
      details: "Details",
      submit: "Report Issue",
      cancel: "Cancel",
      close: "Close",
      workspace: "the workspace",
      sending: "Reporting…",
      done: (project: string) => `Reported to ${project}'s action items.`,
      already: (project: string) => `Already reported in ${project}'s action items.`,
      open: "Open Action Items",
      failed: "The report was not saved. Try again.",
    },
  },
  /**
   * What to say under each failure's title, for a host that has no words of its
   * own to put in `Failure.message`. It never repeats the title.
   */
  failureBody: {
    auth_required: (service = "the app") => `Reconnect ${service}, then try again.`,
    rate_limited: () => "Too many requests at once. Wait a moment, then try again.",
    unavailable: (service = "It") => `${service} isn't answering right now. Try again shortly.`,
    timeout: () => "It took too long, so it was stopped.",
    tool_error: (service = "A tool") => `${service} returned an error, so the run stopped.`,
    forbidden: () => "You don't have access to do this here.",
    internal: () => "The run stopped on an error. Retry, or report it if it happens again.",
  },
  /** Nobody can answer: say how to name an agent. `example` is a name to show. */
  noAgent: (example?: string) =>
    `No agent answers here yet. Name one at the start of your message, such as @${example ?? "name"}.`,
  /** Fallback text for a message that continues a longer one: "(2/3) …". */
  continued: (page: number, of: number, text: string) => `(${page}/${of}) ${text}`,
  /** The one-field form for asking from somewhere with nowhere to type (a Slack shortcut). */
  askForm: {
    title: "Ask the agent",
    label: "What do you need?",
    send: "Send",
    cancel: "Cancel",
  },
  notInChannel: "I'm not in this channel yet. Invite me with `/invite`, then try again.",
  /** A Retry refused because someone else asked for the run. */
  retryNotYours: "Only the person who asked for this can retry it. You can ask again yourself.",
  /** A Retry refused because it can't run here anymore, such as when the agent was removed. */
  retryNotHere: "This can't be retried here anymore. Send a new message instead.",
  /** The agents a person can ask, with how to ask one. */
  agentList: {
    title: "Agents you can ask",
    hint: "Start a message with an agent's name, such as @name, to ask it.",
    noDescription: "No description",
    empty: "No agent can be asked here yet.",
    handle: (name: string) => `@${name}`,
  },
  modelProviders: {
    title: "Model providers",
    lede: "Workspace providers make models available. Choose a model for each agent in its settings.",
    add: "Add OpenAI-Compatible Server",
    configured: "Configured providers",
    available: "Available providers",
    empty: "No providers configured.",
    deployment: "Deployment",
    deploymentHint: "Managed by the deployment",
    workspaceHint: "Managed by the workspace",
    unconfigured: "Not set up",
    setup: "Set Up",
    setupProvider: (name: string) => `Set Up ${name}`,
    enabled: "On",
    activation: (name: string) => `Enable ${name}`,
    manage: (name: string) => `Manage ${name}`,
    status: {
      checking: "Checking",
      operational: "Answering",
      degraded: "Slow",
      down: "Failing",
    },
    check: "Check",
    edit: "Edit",
    remove: "Remove",
    removeProvider: (name: string) => `Remove ${name}`,
    removeHint: "This deletes the provider configuration and its stored key.",
    readFailed: "The providers could not be read.",
    checkFailed: "The provider could not be checked.",
    updateFailed: (name: string) => `The setting for ${name} could not be saved.`,
    removeFailed: "The provider could not be removed.",
    /** The model key variables the server found set where it started (`key_refs`), offered first. */
    foundHint: "Found where the server started.",
    otherVariable: "Another variable",
  },
  /**
   * Workspace settings > Set up: what a new workspace still needs, each row
   * worked out from the workspace as it is, done or not (RFC 0019).
   */
  workspaceSetup: {
    title: "Set up",
    /** Where the person is in the flow: "Step 2 of 5". */
    progress: (at: number, total: number) => `Step ${at} of ${total}`,
    /** The list of steps above the one on screen. */
    steps: "Steps",
    done: "Done",
    notDone: "Not set up",
    next: "Next",
    /** Leaves Set up for the app. Settings opens it again. */
    skip: "Skip",
    finish: "Finish",
    nothing: "Nothing to set up",
    change: "Change",
    provider: {
      title: "Model provider",
      hint: "Agents answer with its models.",
      answers: (name: string) => `${name} answers`,
      unreadable: "Its key cannot be read. Set it up again.",
      choose: "Choose a provider",
      getKey: "Get a key",
      getKeyHint: (name: string) => `Make one in your ${name} account.`,
      openKeys: (name: string) => `Open ${name}`,
      paste: "Give the key",
      pasteHint: "Kept in the secret store, never shown again.",
      key: "Key",
      /** A key the server's configuration names, such as ANTHROPIC_API_KEY. */
      fromServer: (variable: string) => `Use ${variable} from the server`,
      pasteKey: "Paste a key",
      save: (name: string) => `Set Up ${name}`,
      saving: "Saving…",
      failed: "The provider could not be saved. Try again.",
    },
    core: {
      title: "Writer and analyst",
      hint: "Two agents anyone here can ask, from Humagen's Core package.",
      installed: "Installed",
      install: "Install Core",
      installing: "Installing…",
      /** What each of Core's agents is granted. */
      tools: (tools: string[]) => (tools.length ? tools.join(", ") : "No tools"),
      failed: "Core could not be installed. Try again.",
    },
    spend: {
      title: "Spend limit",
      hint: "At the limit, runs ask for approval. Each approval can add up to the amount you choose.",
      blockHint: "Runs stop when the workspace reaches its spend limit.",
      notSet: "Not set",
      set: (amount: string, period: string) => `${amount} a ${period}`,
      amount: (period: string) => `US dollars a ${period}`,
      save: "Save Limit",
      saving: "Saving…",
      failed: "The limit could not be saved. Try again.",
    },
    notifications: {
      title: "Notifications",
      hint: "How alerts and questions reach you.",
      off: "Off",
      /** The priorities that reach the person, and how: "Urgent: Immediately, Normal: Digest". */
      on: (parts: string[]) => parts.join(", "),
      action: "Open Notifications",
    },
    integrations: {
      title: "Integrations",
      hint: "Where people ask agents outside the console. Choose one to set it up.",
      connected: "Connected",
      categories: { chat: "Chat", code: "Code" },
      slack: "Slack",
      slackHint: "People ask agents in channels and direct messages.",
      github: "GitHub",
      githubHint: "Agents review pull requests and answer in issues.",
      install: (name: string) => `Install ${name}`,
      installHint: (name: string) => `${name} asks you to approve it, then brings you back.`,
      slackCreate: "Create the app in Slack",
      slackCreateHint: "Make it from the manifest that humagen slack manifest prints.",
      slackOpen: "Open Slack",
      slackInstall: "Install it to your workspace",
      slackInstallHint: "Then copy its bot token and signing secret.",
      githubCreate: "Create a GitHub App",
      githubCreateHint: "Give it a webhook secret, then make a private key.",
      githubOpen: "Open GitHub",
      githubInstall: "Install it on your account",
      githubInstallHint: "The installation ID is the number at the end of its address.",
      details: "Paste its details",
      detailsHint: "Kept in the secret store, never shown again.",
      team: "Slack team ID",
      token: "Bot token",
      signing: "Signing secret",
      account: "Account or organization",
      appId: "App ID",
      installation: "Installation ID",
      privateKey: "Private key",
      webhookSecret: "Webhook secret",
      answers: "Choose who answers",
      answersHint: "The agent that answers a message that names none.",
      agent: "Agent",
      login: "Its bot login",
      loginPlaceholder: "your-app[bot]",
      connect: "Connect",
      connecting: "Connecting…",
      failed: "It could not be connected. Check the details and try again.",
    },
    name: {
      title: "Your name",
      hint: "How people here see you.",
      label: "Name",
      save: "Save Name",
      saving: "Saving…",
      failed: "Your name could not be saved. Try again.",
    },
    people: {
      title: "People",
      hint: "They signed in and wait for a role.",
      waiting: (n: number) => (n === 1 ? "1 person waiting" : `${n} people waiting`),
      action: "Open People",
    },
  },
  /** The chat bar's + menu and what it selects for a conversation. */
  /** Voice notes recorded in the composer and transcribed by the deployment's speech kind. */
  routerSettings: {
    /** The group on the Workspace settings page. */
    title: "Routing",
    enabled: "Let agents join on their own",
    enabledHint:
      "When a message names no agent, a model asks the best few agents whether to take it, and reads what a message sent while agents work means for their work. Each question is a short call counted in usage and limits. Off, search picks who answers and every follow-up waits its turn.",
    provider: "Router provider",
    providerHint:
      "A model provider the deployment declares or the workspace set up. Its key stays with the provider.",
    noProvider: "None",
    model: "Router model",
    modelHint: "A small, fast model is enough: each answer is one line.",
    modelPlaceholder: "Model name",
    /** Why the controls are off for someone who may change other settings. */
    denied: "Only someone who can manage model providers can change routing.",
    failed: "Routing could not be saved.",
  },
  voiceSettings: {
    /** The settings section and its nav entry. */
    title: "Voice",
    lede: "The service that hears people and speaks agents' answers. With one set up, a voice clip sent in Slack is heard and answered out loud as well as in writing, and the console's microphone uses it too. Without one, the microphone uses the browser's own dictation.",
    /** The kinds, by name. */
    kinds: { groq: "Groq", openai: "OpenAI" } as Record<string, string>,
    off: "Not set up",
    on: "On",
    setUp: "Set Up",
    replaces: (other: string) => `Replaces ${other}`,
    edit: "Edit",
    turnOff: "Turn Off",
    keep: "Keep",
    confirmOff: "Turn Off Voice",
    tryVoice: "Try Voice",
    trying: "Speaking a sample",
    /** What a check heard back from its own sample. */
    heard: (text: string) => `Heard back: "${text}"`,
    /** One line saying how it is set up, never its key. */
    summary: (model: string, voice: string, key: string) => `${model} · voice ${voice} · ${key}`,
    keyKept: "key kept",
    noKey: "no key",
    formTitle: (kind: string) => `Set up ${kind}`,
    changeTitle: (kind: string) => `Change ${kind}`,
    key: "Key",
    keyWay: "How the key is given",
    pasteIt: "Paste it",
    envVar: "Environment variable",
    value: "Value",
    keepsKey: "Leave empty to keep the key it has.",
    keptHint: "Kept in the secret store, never shown again.",
    reference: "Reference",
    referenceHint: "An env:HUMAGEN_ name this server gives the workspace.",
    voice: "Voice",
    more: "Models and prices",
    hearModel: "Transcription model",
    speakModel: "Speech model",
    hearPrice: "Dollars an hour of audio heard",
    minSeconds: "Least seconds billed a recording",
    speakPrice: "Dollars a million characters spoken",
    priceHint:
      "The provider's published price unless you change it. Every call is counted in Usage.",
    badPrice: "A price is dollars, such as 0.04, up to 1000.",
    cancel: "Cancel",
    save: "Save",
    saving: "Saving",
    readOnly: "Only someone who manages the workspace's connections can change voice.",
    loadFailed: "Voice settings could not be read.",
    saveFailed: "Voice could not be saved.",
    offFailed: "Voice could not be turned off.",
    checkFailed: (why: string) => `The sample could not be spoken: ${why}`,
  },
  voice: {
    /** The microphone button, before recording. */
    record: "Record a voice note",
    /** The same button while recording. */
    stop: "Stop recording",
    /** Said while recording, so the person knows the microphone is on. */
    recording: "Recording. Press stop when you are done.",
    /** Said while the server transcribes. */
    transcribing: "Transcribing your voice note.",
    /** The microphone was refused or is missing. */
    denied: "The microphone could not be used. Check that it is allowed for this page.",
    /** The recording was over what the server takes. */
    tooLong: "That voice note is too long. Record a shorter one.",
    /** Transcription failed; the reason is the server's. */
    failed: (why: string) => `The voice note could not be transcribed: ${why}`,
    /** What marks a transcript in a message, as the server marks one from Slack. */
    mark: (language?: string) => (language ? `[Voice note, ${language}]` : "[Voice note]"),
    /** The microphone button where the browser dictates (no speech service): its name, then while it listens. */
    dictate: "Dictate",
    stopDictating: "Stop dictating",
    /** The microphone button's tooltip: what pressing it does to the draft. */
    recordHint: "Record a voice note for this draft",
    dictateHint: "Dictate into this draft",
    /** Why dictation stopped: the browser refused the microphone, heard nothing, or its speech service failed. */
    dictationBlocked: "Dictation is not allowed. Check microphone permissions for this page.",
    noSpeech: "No speech was detected. Try again.",
    speechUnavailable: "The speech service is unavailable. You can keep typing your message.",
  },
  /** The Steps card under an answer: the calls a run made, in order, and each one's state. */
  runSteps: {
    title: "Steps",
    done: (done: number, total: number) => `${done} of ${total} done`,
    list: "Recorded steps",
    skill: (name?: string) => (name ? `Skill · ${name}` : "Skill"),
    state: {
      returned: "Call returned",
      done: "Done",
      failed: "Failed",
      denied: "Denied",
      noResult: "No result",
      waiting: "Waiting",
      pending: "Pending",
      started: "Started",
      requested: "Requested",
      running: "Running",
    },
  },
  /** Emoji reactions under a message: each emoji's name, the picker, and its failure. */
  reactions: {
    like: "Like",
    seen: "Seen",
    celebrate: "Celebrate",
    love: "Love",
    confirmed: "Confirmed",
    flag: "Flag",
    add: "Add reaction",
    failed: "Could not update your reaction. Try again.",
  },
  /** A connection's access check, under its saved credentials. */
  connectionHealth: {
    verified: "Access verified",
    notVerified: "Access not verified",
    unchecked: "Access has not been checked. Saving credentials does not verify them.",
    failed: "Access could not be checked.",
    checking: "Checking…",
    test: "Test Access",
  },
  liveVoice: {
    /** The composer's button that opens live voice, and its tooltip. */
    open: "Talk Live",
    enableInSettings: "Enable in Voice settings",
    /** The view's name, for assistive technology and its header. */
    title: "Live voice",
    /** The one large line that says what is happening. */
    state: {
      connecting: "Connecting",
      listening: "Listening",
      hearing: "Hearing you",
      thinking: "Thinking",
      speaking: "Speaking",
      waiting: "Waiting for you in the session",
      ended: "Ended",
    } as Record<string, string>,
    /** Short hints under the state. */
    hint: {
      listening: "Talk any time. Talking over the agent stops it.",
      waiting: "An approval or a question is open in the session. Answer it there.",
    } as Record<string, string>,
    you: "You",
    /** The state of the conversation as a whole, in the header. */
    pill: { live: "Live", ended: "Ended", off: "Off", unavailable: "Unavailable" },
    /** Buttons. */
    stop: "Stop Speaking",
    end: "End",
    close: "Close",
    retry: "Try Again",
    useMic: "Use Voice Note",
    /** What is left of the conversation's time, and what it has spent. */
    left: (time: string) => `${time} left`,
    spent: (dollars: string) => `${dollars} spent`,
    /** Why live voice cannot start, each with its title and one line. */
    unavailable: {
      off: [
        "Live voice is off",
        "This server has no realtime voice provider. Send a voice note with the microphone instead.",
      ],
      insecure: [
        "Live voice needs a secure page",
        "The browser gives a microphone only to pages served over https or from localhost.",
      ],
      unsupported: [
        "This browser cannot use a microphone here",
        "Open the console in a current browser to talk live.",
      ],
      frame: [
        "The microphone is not allowed in this frame",
        "This page is shown inside another one that does not allow the microphone. Open the console in its own tab.",
      ],
      blocked: [
        "Microphone access is blocked",
        "Allow the microphone for this site in the browser's settings, then try again.",
      ],
      missing: [
        "No microphone was found",
        "Connect a microphone, or check that another app is not using it, then try again.",
      ],
      busy: [
        "Too many live conversations",
        "The workspace has as many live conversations open as it may. End one, then try again.",
      ],
      spend: [
        "A spend limit is reached",
        "Voice calls are paused until the limit resets or an admin raises it.",
      ],
      provider: [
        "The voice provider did not answer",
        "The realtime voice provider could not be reached. Try again in a moment.",
      ],
      failed: ["Live voice could not start", "Try again in a moment."],
    } as Record<string, [string, string]>,
    /** Why a live conversation ended, when it did not end by End. */
    ended: {
      time_limit: "Live voice ended at its time limit. Start it again to go on.",
      cost_limit: "Live voice ended at its cost limit. Start it again to go on.",
      spend_limit: "Live voice ended: a spend limit is reached.",
      provider: "The voice provider stopped answering. Start live voice again to go on.",
      lost: "The connection to the server was lost.",
    } as Record<string, string>,
  },
  chat: {
    slashAttach: "Attach files to this draft",
    slashAgents: "Choose agents to mention",
    slashAction: "Action",
    /** The + button, which opens the menu. */
    plus: "Add to conversation",
    /** The shortcut that opens it, said in its tooltip: Cmd+/ on a Mac, Ctrl+/ elsewhere. */
    plusShortcut: (mac: boolean) => (mac ? "Cmd+/" : "Ctrl+/"),
    /** The sidebar's filter of conversations, and how many filters are on. */
    filter: (on: number) => (on > 0 ? `Filter conversations, ${on} on` : "Filter conversations"),
    /** Why a shared conversation's project can't change from the + menu. */
    projectShared: "A shared conversation stays in the project it was shared in.",
    /** Why someone added to a conversation can't move it. */
    projectStarter:
      "Only the person who started this conversation, or an owner of its project, can move it.",
    /** Why a Slack conversation's project can't change. */
    projectFromSlack: "A conversation started in Slack stays in the project of its Slack channel.",
    /** Why a GitHub issue's or pull request's conversation can't change project. */
    projectFromGitHub: "A conversation started on GitHub stays in the project of its repository.",
    menu: "Add to this conversation",
    closeContext: "Close",
    attach: "Attach Files",
    attachFailed: "Could not read the selected files. Try again.",
    agents: "Agents",
    findAgent: "Find an agent",
    agentsLoading: "Loading agents…",
    noAgents: "No agents can answer in this project.",
    noAgentMatch: "No agent matches.",
    project: "Project",
    chooseProject: "Choose a project",
    projectless: "Workspace",
    channel: "Channel",
    picker: {
      back: "Back",
      done: "Done",
      selected: (count: number) => `${count} selected`,
      channelsIn: (project: string) => `Channels in ${project}`,
      channelsLoading: "Loading channels",
      channelsFailed: "Channels could not be loaded.",
      noChannels: "No channels are available in this project.",
      retry: "Try Again",
      skills: "Skills",
      findSkill: "Find a skill",
      skillsLoading: "Loading skills",
      skillsFailed: "Skills could not be loaded.",
      noSkills: "No skills are available in this project.",
      noSkillMatch: "No skill matches.",
      repos: "Repositories",
      reposLoading: "Loading repositories",
      noRepos: "No repositories are connected.",
      connectGitHub: "Connect GitHub",
    },
    /**
     * The row under Home's composer: one word control per setting a new
     * session has, each saying its value and opening a picker.
     */
    setup: {
      label: "Session settings",
      /** The agents control with no agent mentioned and no default to name. */
      anyAgent: "Any agent",
      agents: (count: number) => `${count} agents`,
      /** Said in the agents picker while the message mentions nobody. */
      defaultAnswers: (agent: string) => `With no mention, ${agent} answers.`,
      bestAnswers: "With no mention, the best fit answers.",
      noRepos: "None",
      /** Why a row cannot change. */
      unreadable: "Could not be read. Reload to try again.",
      notSandboxed: "Runs here are not sandboxed, so there is no image to choose.",
      channelFixed: "A thread in a channel uses the channel's setup.",
      imagesLoading: "Loading images",
      repos: (count: number) => (count === 1 ? "1 repo" : `${count} repos`),
      repoDownload: "Sandbox runs download selected repositories on demand.",
      reposMax: (max: number) => `Pick up to ${max}.`,
      findRepo: "Find a repository",
      noRepoMatch: "No repository matches.",
      findImage: "Find an image",
      noImageMatch: "No image matches.",
    },
    /** Where the conversation is filed, in the composer's bar, as a list. */
    selected: "Selected for this conversation",
    removeProject: (where: string) => `Remove ${where}`,
    /** Agents a draft mentions that can't answer in the project picked. Their mentions stay. */
    notHere: (agents: string[]) =>
      `${agents.join(", ")} can't answer in this project. Pick another project, or mention another agent.`,
    /** The chat bar's prompt. */
    placeholder: "Ask anything",
    /** The chat bar is drawn before the agents are read: the @ menu's row, and what a screen reader hears, until they are. */
    loadingAgents: "Loading agents",
    /** A message sent before the agents are read stays in the bar, read-only, and is sent when they arrive. */
    gettingReady: "Getting agents ready. Your message sends when they are.",
    /** The tooltip of Cancel beside it, which gives the message back to edit. */
    cancelHeldHint: "Keep editing instead (Esc)",
    /** The agents could not be read. The draft stays in the bar. */
    agentsFailed: "Agents could not be loaded.",
    /** Home's suggestions, as a list. */
    suggestions: "Suggested prompts",
    /**
     * The + menu's starters into the entry agent, which every workspace has:
     * each writes its words in the chat bar (RFC 0019). Core's and Review's
     * starters follow once the Store package is installed.
     */
    starters: {
      build: { label: "Build an Agent", text: "Build an agent that " },
      connect: { label: "Connect My Tools", text: "Help me connect my tools." },
      explore: { label: "What Can Agents Do Here", text: "What can agents do in this workspace?" },
    },
    scrollBack: "Scroll Back",
    scrollOn: "Scroll On",
    /** The selection could not be saved on the conversation. */
    saveFailed: "The conversation's agents could not be saved. Try again.",
  },
  /**
   * Who answers a message that tags no agent. The default `*` lets every
   * agent available here decide for itself whether to answer.
   */
  auto: {
    handle: "Everyone decides",
    description: "Each agent available here decides for itself whether to answer.",
    /** Under the composer: who answers a message that tags nobody. */
    answers: (handle: string) => `@${handle} answers`,
    nobody: "Nobody answers; tag an agent",
    /** No agent took the message, so it waits for a person. */
    noFit: "No agent took it. It waits for a person to answer or tag an agent.",
    /** Nothing answers here by default, so the person names an agent. */
    tagOne: (example?: string) => `Tag an agent, for example @${example ?? "name"}.`,
    /** Where a default comes from: "from Field". */
    from: (project: string) => `from ${project}`,
    /** The composer's menu of who answers. */
    choose: "Choose who answers",
    /** Marks the agent that answers untagged messages where the person is. */
    defaultChip: "Default",
    /** Everyone decides is the default, and an agent has joined. */
    picks: (agent: string) => `@${agent} joined on its own`,
    picksWho: "Agents decide for themselves who answers",
    /** The composer's prompt with nobody to answer yet. */
    tagToAsk: "Tag an agent to ask",
  },
  /** The control for the root's default, which every project inherits. */
  workspaceDefault: "Workspace Default",
  /** The control that makes an agent live in a project. */
  livesHere: "Lives Here",
  /** Where an agent comes from, on a project's Agents tab. */
  agentPlace: {
    livesIn: (project: string) => `Lives in ${project}`,
    loses: (n: number) => `${n} ${n === 1 ? "place" : "places"} will lose this agent.`,
    livesHere: "Lives here",
    fromProject: (title: string) => `from ${title}`,
    failed: "Where the agent lives could not be changed.",
  },
  /** Who sees an agent, on its Access tab and in the agent list. */
  agentAccess: {
    title: "Who can use it",
    label: "Who can use it",
    /** Under the choice: seeing an agent is what lets a person ask it. */
    hint: "Who sees it, mentions it and starts sessions with it. Takes effect at once.",
    private: "Private",
    privateHint: "Only you see it. It answers only where you alone read.",
    workspace: "Workspace",
    workspaceHint: "Everyone in the workspace sees it.",
    membersOf: (project: string) => `Members of ${project}`,
    membersHint: (project: string) => `Only members of ${project} see it.`,
    failed: "Who sees the agent could not be changed.",
  },
  /** Who and what is in the workspace, readable by everyone in it. */
  directory: {
    title: "People",
    lede: "Everyone in this workspace and their role.",
    tabs: { people: "People", agents: "Agents", projects: "Projects" },
    search: "Search the directory",
    empty: {
      people: "Nobody is listed yet. People appear here once they sign in.",
      agents: "No agents yet.",
      projects: "No projects yet. Everything is filed in the workspace itself.",
    },
    noMatch: "Nothing matches that search.",
    /** A person's handle, which is how they are tagged. */
    handle: (handle: string) => `@${handle}`,
    /** How many more of a person's projects there are than their row names. */
    moreProjects: (more: number) => `+${more}`,
    /** Marks the reader's own row. */
    you: "You",
    /** A person's roles at the right of their row: "Admin". */
    role: (roles: string[]) =>
      roles.length
        ? roles.map((r) => r.charAt(0).toUpperCase() + r.slice(1)).join(", ")
        : "No role",
    /** Under the list: why no role can be changed here. */
    rolesSet: "The server's configuration sets each role.",
    /** The reader's own name, changed in place on their row. */
    editName: "Edit Your Name",
    yourName: "Your name",
    saveName: "Save",
    cancelName: "Cancel",
    nameFailed: "Your name could not be saved. Try again.",
    more: "Show More",
    failed: "The directory could not be read.",
    /** A project's row: what it holds besides its tasks. */
    holds: (schedules: number, notes: number) =>
      [
        schedules ? `${schedules} ${schedules === 1 ? "schedule" : "schedules"}` : "",
        notes ? `${notes} ${notes === 1 ? "note" : "notes"}` : "",
      ]
        .filter(Boolean)
        .join(", "),
    /** People's tabs: everyone with a role, and who signed in holding none (RFC 0019). */
    views: { label: "People views", people: "People", waiting: "Waiting" },
    waiting: {
      empty: "Nobody is waiting.",
      failed: "Who is waiting could not be read.",
      /** When they last signed in, as `ago` says it: "Signed in yesterday". */
      seen: (when: string) => `Signed in ${when}`,
      /** What a grant names under primary sign-in. */
      id: (subject: string) => `Person ID ${subject}`,
      /** The identity provider groups that grant each role, for an admin to add them to. */
      grants: "Groups that grant a role",
      grant: (role: string, groups: string[]) => `${role}: ${groups.join(", ")}`,
    },
  },
  /** Raising a limit to an amount the reader types. */
  raiseLimit: "Raise Limit",
  raiseLimitTitle: "Raise the limit",
  newLimit: "New limit",
  /** A number field's label with its unit: "New limit ($)", "New limit (runs)". */
  amountLabel: (label: string, unit: string) =>
    unit === "usd" ? `${label} ($)` : `${label} (${unit})`,
  /** Labels a message that continues a longer one. */
  part: (n: number) => `Part ${n}`,
  /** Under the field: the new limit must be more than the current one. */
  moreThan: (amount: string) => `More than ${amount}`,
  /** A turn still running after its live output was closed. Said once, in words, never animated. */
  stillWorking: (name: string) =>
    `${name} is still working on this. The answer will appear here when it's ready.`,
  /** What Slack says under the rating buttons, which can't show which one was pressed. */
  rated: { up: "Rated helpful", down: "Rated not helpful" },
  /** Where a schedule's answers go, and the weekly recap a project can add. */
  automations: {
    title: "Automations",
    /** What starts an automation is its trigger. A schedule is the one trigger there is. */
    lede: "Work an agent starts without being asked. Each one runs on a schedule, each run is a session, and its answer goes where you choose.",
    newSchedule: "New Automation",
    empty: "No automations yet",
    /** The empty state's one action: the Examples tab. */
    browseExamples: "Browse Examples",
    /** The page's two tabs: the automations there are, and the examples the server offers. */
    views: {
      label: "Automation views",
      list: "Automations",
      examples: "Examples",
      housekeeping: "Housekeeping",
    },
    /** The New Automation arrow's name: its menu starts the form from an example. */
    startFrom: "Start from an example",
    example: { weekly_brief: "Weekly brief", weekly_update: "Weekly update" },
    /** Every example the server offers is made already. */
    noExamples: "No examples to start from",
    search: { list: "Search automations", examples: "Search examples" },
    noMatch: "Nothing matches that search.",
    active: "Active",
    paused: "Paused",
    /** The toolbar's menu row to the durable work items (/assignments): an owner, a goal, a definition of done. */
    workItems: "Work Items",
  },
  /**
   * Settings › Workspace › Events (RFC 0021): each system event, the agent
   * that acts on it, and its own settings.
   */
  systemEvents: {
    title: "Events",
    label: "System events",
    columns: {
      event: "Event",
      handler: "Handled by",
      produces: "Produces",
      week: "Last 7 days",
      state: "State",
    },
    on: "On",
    off: "Off",
    automatic: "Automatic",
    back: "Events",
    handler: "Handled by",
    handlerHint: "Only agents that meet this event's contract are listed.",
    defaultChoice: (name: string) => `${name} (default)`,
    switchLabel: "On",
    switchHint: "Off, the platform keeps what it has and does not ask an agent.",
    produces: "Produces",
    contract: "Contract",
    contractLine: (tools: string, model: string) => `Tools: ${tools}. Model: ${model}.`,
    reads: "Reads",
    week: (runs: number, spend?: string) =>
      `${runs} ${runs === 1 ? "run" : "runs"}${spend ? ` and ${spend}` : ""} in the last 7 days`,
    rename: "Rename as the topic moves",
    renameHint: "Never replaces a title a person gave.",
    maxLength: "Maximum length (characters)",
    maxLengthHint: "From 20 to 200.",
    memoryReview: "Keep personal notes automatically",
    memoryReviewHint:
      "Shared notes still need approval. Notes containing personal data are refused.",
    automations: "Automations",
    automationsHint: "People add their own handlers to this event in Automations.",
    seeRuns: "See Runs",
    openAutomations: "Open Automations",
    notFound: "No such event",
    readOnly: "Only an admin can change these.",
    couldNotRead: "The events could not be read.",
    couldNotSave: "The event could not be saved.",
    tools: { own: "the agent's own", read: "read tools the work narrows", none: "none" } as Record<
      string,
      string
    >,
    models: {
      any: "any",
      small: "a small model",
      structured: "one that answers in the event's schema",
      none: "none",
    } as Record<string, string>,
    /** The agent page's read-only line. */
    actsOn: "Acts on",
    /** Each system event's name, by key, as the agent page's line names it. */
    names: {
      "message.unaddressed": "A message names no agent",
      "call.held": "A call is held",
      "session.started": "A session starts",
      "turn.ended": "A turn ends",
      "summary.due": "A conversation grows long",
      "alert.opened": "An alert opens",
      "skill.loaded": "A skill is loaded",
    } as Record<string, string>,
  },
  /** Automations › Housekeeping: what each default handler did, over 7 days. */
  housekeeping: {
    label: "Default handlers",
    columns: {
      handler: "Handler",
      agent: "Agent",
      runs: "Runs",
      cost: "Cost",
      last: "Last run",
      when: "When",
      produced: "Produced",
      outcome: "Outcome",
    },
    empty: "No runs in the last 7 days",
    outcomes: { done: "Done", failed: "Failed", stopped: "Stopped", skipped: "Skipped" } as Record<
      string,
      string
    >,
    rules: "Rules",
    behind: "Behind",
    setAside: (n: number) => `${n} set aside`,
    shadow: "Shadow",
    edit: "Open in Events",
    back: "Housekeeping",
    deadTitle: "Set aside",
    sendAgain: "Send Again",
    sent: "Sent again.",
    couldNotSend: "It failed again and stays set aside.",
    couldNotRead: "Housekeeping could not be read.",
    runsLabel: (job: string) => `${job} runs`,
  },
  /** Work a session's agents keep at for it: shown in that session's Details, nowhere else. */
  background: {
    title: "Background",
    stopLabel: (text: string) => `Stop: ${text}`,
    stop: "Stop",
    couldNotStop: "It could not be stopped",
    kind: { watch: "Watch", goal: "Goal", task: "Task" } as Record<string, string>,
    state: {
      active: "Active",
      done: "Done",
      expired: "Ran out",
      stopped: "Stopped",
      failed: "Failed",
    } as Record<string, string>,
    working: "Working",
    every: (every: string) => `Every ${every}`,
    checks: (runs: number) => (runs === 1 ? "1 check" : `${runs} checks`),
    turns: (runs: number, limit: number) => `Turn ${runs} of ${limit}`,
    next: (when: string) => `Next ${when}`,
    nextSoon: "Next run soon",
    stopsIn: (when: string) => `Stops ${when}`,
  },
  schedules: {
    deliver: "Send to",
    deliverHint: "Where each run's answer goes. A recap that finds nothing to say sends nothing.",
    alsoPost: "Also post the answer to",
    /** The toggle for a schedule that sends its answer to its creator, as a Weekly Brief does. */
    sendInbox: "Its Creator",
    /** The toggle for a schedule that posts its answer in its project, as a Weekly Update does. */
    sendProject: "Its Project",
    connection: "Connection",
    slackChannel: "Slack channel id",
    githubIssue: "Issue",
    sentTo: (deliver: string | undefined, to: string | undefined) =>
      deliver === "slack"
        ? `Slack ${to ?? ""}`
        : deliver === "github"
          ? `GitHub ${to ?? ""}`
          : deliver === "project"
            ? "Its project"
            : deliver === "inbox"
              ? "Its creator"
              : "",
    deliverNone: "Keep in the conversation",
    /** A new schedule is the reader's own; an existing one goes to whoever created it. */
    deliverInbox: (mine: boolean) => (mine ? "Send to my inbox" : "Send to its creator's inbox"),
    deliverProject: "Post to the project",
    addWeeklyRecap: "Add Weekly Recap",
    recapText: (title: string) => `What changed in ${title} since the last recap?`,
    recapDescription: "A weekly recap of this project, posted to its inbox",
    recapHint: (agent: string) =>
      `Each Monday morning ${agent} looks at what changed here and posts it to the project.`,
    hasRecap: "This project has a weekly recap.",
    /** A schedule the platform file declares: run and pause it here, change it in the file. */
    managed: "From the platform file. Change it there.",
    tab: "Schedules",
    none: "Nothing runs on a timer here.",
    /**
     * When a schedule runs, in words. `at` is a time of day, "9:00" or
     * "08:09", read in `zone`, which is named after it: UTC when it is left
     * out, and no zone when it is "" (a quick pick, whose zone the form shows
     * beside it). `day` is 0 for Sunday to 6 for Saturday.
     */
    when: {
      everyMinute: "Every minute",
      hourly: "Hourly",
      hourlyAt: (minute: number) => `Hourly at minute ${minute}`,
      daily: (at: string, zone = "UTC") => `Daily at ${at}${zone ? ` ${zone}` : ""}`,
      weekdays: (at: string, zone = "UTC") => `Weekdays at ${at}${zone ? ` ${zone}` : ""}`,
      weekends: (at: string, zone = "UTC") => `Weekends at ${at}${zone ? ` ${zone}` : ""}`,
      weekly: (day: number, at: string, zone = "UTC") =>
        `${["Sundays", "Mondays", "Tuesdays", "Wednesdays", "Thursdays", "Fridays", "Saturdays"][day]} at ${at}${zone ? ` ${zone}` : ""}`,
      everyMinutes: (n: number) => `Every ${n} minutes`,
      everyHours: (n: number) => `Every ${n} hours`,
    },
    /** The form's field for the IANA zone a schedule is read in, the person's saved zone at first. */
    zone: "Time zone",
    /** How many times a schedule runs on a day it runs, so its cost shows before it is made. */
    runsADay: (n: number) => `${n.toLocaleString("en-US")} ${n === 1 ? "run" : "runs"} a day`,
    /** Under When: the expression in words, then its runs a day, either left out when unknown. */
    whenHint: (said?: string, runs?: string) => [said, runs].filter(Boolean).join(", "),
    /** The toggle for a Weekly Brief's delivery, on a schedule the reader is making. */
    sendMine: "My Updates",
    /** Under the toggles, while what the schedule posts in its project waits for the owners. */
    heldForOwners: "Each post waits for the project's owners to publish it",
    /**
     * The fields of an approval card for a schedule an agent proposes from a
     * conversation (create_schedule, update_schedule): what it checks, how
     * often, which agent, where it posts, and when it runs next.
     */
    proposal: {
      name: "Schedule",
      checks: "Checks",
      every: "How often",
      agent: "Agent",
      posts: "Posts",
      nextRun: "Next run",
      postsHere: "In this Slack channel, only when something fires",
      postsSlack: (channel: string) => `In Slack channel ${channel}, only when something fires`,
      postsGitHub: (issue: string) => `On ${issue}, only when something fires`,
      postsInbox: "To your inbox, only when something fires",
      postsNowhere: "Nowhere: each answer stays in its own session",
    },
  },
  /** The one-field form a Slack mention or an expert's question opens to reply. */
  replyModal: {
    title: "Reply",
    label: "Your reply",
    answerLabel: "Your answer",
    placeholder: "Write a reply",
    send: "Send",
    cancel: "Cancel",
  },
  home: {
    suggestedActions: "Suggested next steps",
    draftAction: "Draft a reply",
    /** A next step's ⋯, and its one row, which leaves it off Home. */
    stepMore: "More for this step",
    dismissStep: "Dismiss",
    dismissStepFailed: "The step could not be dismissed.",
    nextActionDraft: (action: string) => `Continue with this next step:\n\n${action}`,
    greeting: (first: string, assistant: string) => `Hi ${first}, I'm ${assistant}.`,
    /** Follows the host's intro: how to reach the assistant from here. */
    reachWeb: "Ask me something and I'll hand it to the right one, or pick where to start below.",
    reachSlack: (handle: string) =>
      `Mention **@${handle}** in a channel, send me a message, or start from here.`,
    askLabel: "What should we work on?",
    /** In the composer's place while agents cannot answer (`ready` on GET /api/v1/me). */
    notReady: "Agents cannot answer yet",
    /** Its one action for someone who may fix why: the page that does. */
    setUp: "Set Up",
    askPlaceholder: "Ask anything",
    ask: "Ask",
    attach: "Attach a File",
    answeredBy: "Answered by",
    anyAgent: "Agents decide for themselves",
    startHere: "Start here",
    /** Each way to start. `slack` is its button on the Slack Home tab, where it has one. */
    starts: {
      talk: {
        label: "Talk to an agent",
        description: "Pick one by name or let the router choose.",
        slack: "Ask a Question",
      },
      build: {
        label: "Build or change an agent",
        description: "Describe it. The author drafts it and you approve the change.",
        slack: "Build an Agent",
      },
      search: {
        label: "Search what agents know",
        description: "Docs and wiki pages, with the passage each answer came from.",
        slack: "Search Context",
      },
      review: {
        label: "Review what needs you",
        description: "Approvals and questions agents are waiting on.",
      },
      runs: {
        label: "See what is running",
        description: "Runs in flight, what they cost, and how to stop one.",
      },
      schedule: {
        label: "Schedule recurring work",
        description: "A nightly digest, a weekly review, a check every hour.",
      },
    } as Record<string, { label: string; description: string; slack?: string }>,
    needsYou: "Needs you",
    nothingWaiting: "Nothing needs you right now, and no alerts are open.",
    /** The page's one-line point, after the greeting. */
    notificationCount: (n: number) =>
      n === 0 ? "Nothing needs you" : `${n} notification${n === 1 ? "" : "s"}`,
    /** The tag before when it arrived, so severity is said in words. */
    notificationTag: (kind: string, severity?: string) =>
      kind === "alert"
        ? severity === "critical"
          ? "Critical alert"
          : severity === "warning"
            ? "Warning alert"
            : "Alert"
        : "Inbox",
    moreWaiting: (n: number) => `${n} more in the inbox`,
    /** An inbox item above normal, said in words before when it came. A normal one says nothing. */
    urgency: { critical: "Urgent", warning: "Warning" } as Partial<Record<string, string>>,
    whatsNew: "What's new",
    nothingNew: "Nothing new from your projects.",
    moreUpdates: (n: number) => `${n} more under What's new`,
    /** The console's Needs you box: its way to the rest. */
    openInbox: "Open Notifications",
    /** What's new's way to every announcement in the inbox. */
    seeAll: "See All",
    /** A box on Home before what it lists has been read. */
    loading: "Loading",
    needsFailed: "What needs you could not be loaded. It is all in the inbox.",
    newsFailed: "What's new could not be loaded. It is all in the inbox.",
    /** Home for a person with nothing waiting and nothing new: what Home is for. */
    banner: {
      failed: "The announcement could not be updated. Try again.",
      label: "Company announcement",
      markRead: "Mark as Read",
      hide: "Hide for Me",
      open: "Open",
    },
    findHelp: {
      title: "Find an Agent or Project",
      description: "Describe your work to choose a matching agent and project.",
      label: "Describe the work",
      placeholder: "What are you working on?",
      search: "Find Matches",
      searching: "Finding matches",
      empty: "No matching projects and agents you can read were found.",
      failed: "Matches could not be loaded. Try again.",
      choose: "Use This Match",
      back: "Back",
    },
    welcome: {
      title: "Welcome to Humagen",
      text: "Your conversations start in your personal project. Publish a reviewed result to a shared project when it is ready.",
      /** For a person who cannot start a conversation here. */
      quiet: "When an agent needs you, or someone posts in one of your projects, it shows here.",
    },
    yourProjects: "Your projects",
    noProjects: "You are not in any project yet.",
    moreProjects: (n: number) => `${n} more in Projects`,
    /** A row's way in on Slack, where the title is not a link. */
    open: "Open",
    moreAlerts: (n: number) => `${n} more open alert${n === 1 ? "" : "s"}`,
    review: "Review",
    whoAnswers: "Who answers you",
    meetAgents: "Meet your agents",
    askAgentSlack: (app: string, handle: string) => `Ask with @${app} @${handle}.`,
    askAgentWeb: (handle: string) => `Ask with @${handle}.`,
    startersOf: (name: string, titles: string[]) => `${name} can: ${titles.join(" · ")}`,
    dmRouting: "In direct messages, send my questions to",
    connections: "Plugins",
    manageAll: "Manage all",
    connectedTo: (account: string) => `Connected to ${account}`,
    connectedHere: "Connected for this workspace.",
    connected: "Connected",
    notConnected: "Not connected.",
    adminCanAdd: "Not connected. An admin can add it.",
    connect: "Connect",
    personal: "Your own accounts",
    personalWeb: "Agents act as you only where you have connected an account. Nothing is shared.",
    personalSlack: "Agents act as you only where you have connected one.",
    personalCount: (n: number) => `${n} connected`,
    connectAccount: "Connect an Account",
    access: "Your access",
    /** "You are signed in through X as an **operator**, because you are in the group `eng-oncall`." */
    signedIn: (via: string | undefined, role: string, group?: string) => {
      const article = /^[aeiou]/i.test(role) ? "an" : "a";
      return `You are signed in${via ? ` through ${via}` : ""} as ${article} **${role}**${group ? `, because you are in the group \`${group}\`` : ""}.`;
    },
    noRole: (via: string | undefined) =>
      `You are signed in${via ? ` through ${via}` : ""}, but no rule grants you a role yet. An admin can add one to the access policy.`,
    allows: (what: string) => `You can ${what}.`,
    denies: (what: string) => `You cannot ${what}.`,
    why: "Why can I do this?",
    whyNot: "Why can't I do more?",
    policy: "Read the access policy",
    /** The Slack tab's one line about access. */
    signedInAs: (name: string, role?: string) =>
      role ? `Signed in as ${name}, ${role}.` : `Signed in as ${name}, with no role yet.`,
    openConsole: (url: string) => `[Open the console](${url}) for runs, schedules and access.`,
  },
  /** The project tree: its kinds, where a project sits, and what a person does with one. */
  projects: {
    actionItems: {
      title: "Action items",
      empty: "Next actions from project conversations appear here.",
      source: "Source conversation",
      assign: "Assign",
      agent: "Choose an agent",
      send: "Send to agent",
      unavailable: "No agents are available for this project.",
      failed: "Could not load action items.",
      agentsFailed: "Could not load available agents.",
      sendFailed: "Could not start the assignment.",
      more: "Load older conversations",
      completed: "Results",
      /** A failed run a person reported (Report Issue on its failure). */
      bug: "Bug",
      reportedBy: (name: string, when: string) =>
        name ? `Reported by ${name} ${when}` : `Reported ${when}`,
      showDetails: "Show Details",
      hideDetails: "Hide Details",
      status: {
        open: "Open",
        /** An item the agent proposed beside its next action (record_outcome's next_actions). */
        proposed: "Proposed",
        ready: "Ready to start",
        active: "In progress",
        waiting: "Needs input",
        blocked: "Blocked",
        done: "Result ready",
        cancelled: "Cancelled",
      },
    },
    companyName: "Workspace",
    personalTitle: "Personal",
    companyStart: "Start in the workspace",
    unreadUpdates: "Unread updates",
    loading: "Loading projects",
    pinned: "Pinned",
    title: "Projects",
    /** A kind in words, on a row and in a project's meta line. */
    kind: { company: "Company-wide", team: "Team", account: "Account" } as Record<string, string>,
    /** Projects of a kind, as the Projects page's kind filter names them. */
    group: { company: "Company-wide", team: "Teams", account: "Accounts" } as Record<
      string,
      string
    >,
    anyKind: "All kinds",
    kindFilter: "Kind",
    search: "Search projects",
    /** How the Projects page orders its cards. Pinned ones come first in any order. */
    sort: {
      label: "Sort by",
      activity: "Last activity",
      name: "Name",
      created: "Created",
    },
    /** A card's last activity: "Updated 2 days ago". */
    updated: (when: string) => `Updated ${when}`,
    /** On a card whose project only its members read. */
    private: "Private",
    details: "Details",
    moreAgents: (count: number) => `+${count} more agents`,
    /** The workspace is the root of the tree. */
    workspace: "Workspace",
    workspaceHint: "Holds every project. Its instructions and notes reach every agent.",
    /** Where a row sits when the row above it is not its parent: "in Field › Globex". */
    within: (path: string[]) => `in ${path.join(" › ")}`,
    empty: "No projects yet",
    noMatch: "No project matches.",
    allProjects: "All projects",
    /** Before the agent that answers a project's untagged Slack and GitHub messages, in its meta line: "Lead globex-helper". */
    lead: "Lead",
    missing: (name: string) => `No project named ${name}`,
    missingHint: "It may have been deleted, or you may not be allowed to see it.",
    breadcrumb: "Where this project sits",
    newProject: "New Project",
    newSubProject: "New Sub-project",
    createProject: "Create Project",
    creating: "Creating…",
    editProject: "Edit Project",
    deleteProject: "Delete Project",
    saveChanges: "Save Changes",
    saving: "Saving…",
    cancel: "Cancel",
    /** New Project in the composer's project picker goes back to the list. */
    back: "Back",
    newTask: "New Conversation",
    form: {
      heading: "New project",
      title: "Title",
      titleHint: "What people see. It can change.",
      name: "Name",
      nameHint: "Can't change later. Letters, digits, spaces, dashes and underscores.",
      kind: "Kind",
      parent: "Inside",
      topLevel: "Top level",
      description: "Description (optional)",
      customer: "Customer (optional)",
      externalId: "Customer id elsewhere (optional)",
      url: "Link to the customer's record (optional)",
      governed: "Only those who govern projects make company-wide ones.",
      /** Who reads a project made from the Projects page. */
      access: "Access",
      accessPrivate: "Private",
      accessPrivateHint: "You and the people you add",
      accessWorkspace: "Workspace",
      accessWorkspaceHint: "Everyone in the workspace",
      /** A name with nothing in it a project's name can hold. */
      nameNeeded: "Use at least one letter or digit.",
      /** Above the templates a new project may start from, Blank first (`projectTemplates.blank`). */
      startFrom: "Start from",
      /** A name another project has. */
      taken: (name: string) => `A project named "${name}" already exists. Choose another name.`,
      /** Under the kind, for an account: who sees it. */
      accountMembersOnly:
        "Accounts are members only: you, the people you add and the owners above see it. Under a project everyone owns, everyone sees it.",
    },
    count: {
      running: (n: number) => `${n} running`,
      review: (n: number) => `${n} to review`,
      tasks: (n: number) => `${n} ${n === 1 ? "conversation" : "conversations"}`,
      below: (n: number) => `${n} ${n === 1 ? "sub-project" : "sub-projects"}`,
      active: (when: string) => `active ${when}`,
    },
    tab: {
      overview: "Overview",
      context: "Context",
      agents: "Agents",
      schedules: "Schedules",
      channels: "Channels",
    } as Record<string, string>,
    /** A project's Agents tab: what it turns on, and who answers untagged messages. */
    agents: {
      available: "Available here",
      availableHint:
        "Agents that may answer here and below: what this project and those above it enable, the agents that live here, narrowed by every allow list on the way.",
      everyPlatform: "Every Workspace agent",
      noneAvailable: "No agent may answer here. Enable one, or let one live here.",
      default: "Default",
      defaultHint:
        "Answers a message that tags no agent, here and below. A project below can set its own.",
      inherit: "Inherit",
      inherits: (agent: string, from: string) => `Inherits @${agent} from ${from}`,
      /** The default inherited is `*`: every agent available decides for itself. */
      inheritsDecide: (from: string) => `Inherits Everyone decides from ${from}`,
      nobody: "Nobody answers untagged messages here. A message has to tag an agent.",
      answers: (agent: string) => `@${agent} answers untagged messages here.`,
      /** The default here is `*`. */
      decide:
        "Each agent available here decides for itself whether to answer an untagged message. When none does, it waits for a person.",
      enable: "Enable",
      enableHint:
        "Workspace agents this project enables for itself and everything below. It adds to what the projects above enable.",
      enableEvery: "Every Workspace agent",
      enableEveryHint:
        "Every agent that lives in no project. An agent that lives in a project is never reached this way.",
      enableNone: "Enables nothing of its own.",
      addAgent: "Add Agent",
      allow: "Only these may run",
      allowHint:
        "When on, only the agents listed may answer here and below. A project below can only narrow it further.",
      allowEmpty: "Name at least one agent, or turn this off.",
      save: "Save Agents",
      saved: "Saved",
      governed: "Only those who govern projects change the workspace's agents and its default.",
      managed: "The platform file sets these agents. They can't be changed here.",
      lives: "Lives here",
      livesHint: "Agents that live in this project answer here and below, and nowhere else.",
      noneLive: "No agent lives here.",
      failed: "The agents could not be saved.",
    },
    tasks: "Conversations",
    noTasks:
      "Start a conversation here to keep its execution history and shared context in this project.",
    includeBelow: "Include sub-projects",
    includeBelowHint: "Also list the conversations filed in the projects below this one.",
    moreTasks: "See More",
    subProjects: "Sub-projects",
    noSubProjects: "Nothing sits below this project yet.",
    deepest: "Projects go at most four levels deep, so nothing can sit below this one.",
    limits: "Limits",
    /** A limit set higher up the tree that also holds this project: "Field's limit also applies here". */
    limitAbove: (title: string) => `${title}'s limit also applies here`,
    workspaceLimit: "The workspace's limit also applies here",
    managed: "The platform file declares this project. Fields it sets can't be changed here.",
    governed: "Only those who govern projects change the workspace and company-wide projects.",
    stale: "Someone changed this project since you opened it. Its latest version is shown now.",
    /**
     * One project's page: Home's composer over its recent sessions, and
     * beside them what every session in it is given.
     */
    page: {
      /** The composer's placeholder: "New session in Globex". */
      composer: (title: string) => `New session in ${title}`,
      /** The title row's trail, for assistive technology. */
      where: "Breadcrumb",
      recents: "Recents",
      /** The project's setup: steps to get started, or a summary beside Recents. */
      setup: {
        title: "Setup",
        steps: "Get started",
        /** How many steps are done: "2 of 5 set up". */
        progress: (done: number, total: number) => `${done} of ${total} set up`,
        done: "Done",
        notDone: "Not set up",
        show: "Show",
        hide: "Hide",
      },
      noSessions: "No sessions yet",
      untitled: "Untitled session",
      showMore: "Show More",
      loadingMore: "Loading…",
      sessionsFailed: "The sessions could not be loaded.",
      retry: "Try Again",
      /** The side column, for assistive technology. */
      side: "Project settings",
      editHeading: "Edit project",
      save: "Save",
      saving: "Saving…",
      cancel: "Cancel",
      /**
       * How the project stands, in one muted line under its title, each
       * fact a field of its own: "2 running", "1 unread", "14 sessions".
       */
      standing: {
        /** The line, for assistive technology. */
        label: "How it stands",
        running: (n: number) => `${n} running`,
        unread: (n: number) => `${n} unread`,
        sessions: (n: number) => `${n} ${n === 1 ? "session" : "sessions"}`,
        subProjects: (n: number) => `${n} ${n === 1 ? "sub-project" : "sub-projects"}`,
        /** The one dot on its row in Projects: runs in flight, else something unread. */
        dot: { working: "Working", unread: "Unread" },
      },
      /** Post Update in the project's ⋯: an announcement to its members, in a sheet. */
      update: {
        menu: "Post Update",
        heading: "Post update",
        post: "Post Update",
        posted: "Update posted",
        failed: "The update could not be posted. Try again.",
      },
      /** History in the project's ⋯: what changed on it, in a sheet. */
      history: {
        menu: "History",
        heading: "History",
      },
      files: {
        title: "Files",
        /** How many files it holds: "3 files". */
        count: (n: number) => `${n} ${n === 1 ? "file" : "files"}`,
        add: "Add",
        view: "View",
        addLabel: "Add Files",
        viewLabel: "View Files",
        /** The sheet of a project with no files: its title, over Open Files. */
        none: "No files yet",
        /** The rest past the first files the sheet lists: "and 12 more". */
        more: (n: number) => `and ${n} more`,
        open: "Open Files",
      },
      instructions: {
        title: "Instructions",
        add: "Add",
        edit: "Edit",
        view: "View",
        addLabel: "Add Instructions",
        editLabel: "Edit Instructions",
        viewLabel: "View Instructions",
        /** Under the editor: "120 / 4,000". */
        count: (n: number) => `${n.toLocaleString()} / 4,000`,
        failed: "The instructions could not be saved. Try again.",
      },
      context: {
        title: "Context",
        /** How many corpora it attaches: "3 corpora". */
        count: (n: number) => `${n} ${n === 1 ? "corpus" : "corpora"}`,
        /** A corpus in the list a reader sees: "HR policies, 3 sources". */
        corpus: (title: string, sources: number) =>
          `${title}, ${sources} ${sources === 1 ? "source" : "sources"}`,
        add: "Add",
        edit: "Edit",
        view: "View",
        addLabel: "Add Context",
        editLabel: "Edit Context",
        viewLabel: "View Context",
        /** The sheet, when the reader may read no corpus. */
        noCorpora: "No corpora to attach",
        /** Under No corpora to attach, for someone who may add knowledge: it opens Knowledge. */
        addSource: "Add Source",
        failed: "The context could not be saved. Try again.",
        stale:
          "Someone changed this project's context since you opened it. Its latest is shown now.",
      },
      memory: {
        title: "Memory",
        /** The card: "3 notes, 1 waiting". */
        summary: (notes: number, waiting: number) =>
          [
            `${notes} ${notes === 1 ? "note" : "notes"}`,
            ...(waiting > 0 ? [`${waiting} waiting`] : []),
          ].join(", "),
        view: "View",
        viewLabel: "View Memory",
        /** The row's action while there are no notes yet. */
        addRow: "Add",
        addLabel: "Add Memory",
        none: "No notes",
        waiting: "Waiting for approval",
        kept: "Notes",
        keep: "Keep",
        discard: "Discard",
        forget: "Forget",
        /** A pending note's controls: "Keep note: The launch is Tuesday". */
        keepLabel: (text: string) => `Keep note: ${text}`,
        discardLabel: (text: string) => `Discard note: ${text}`,
        forgetLabel: (text: string) => `Forget note: ${text}`,
        note: "New note",
        add: "Add Note",
        failed: "The notes could not be changed. Try again.",
      },
      scheduled: {
        title: "Scheduled",
        /** How many schedules it has: "2 schedules". */
        count: (n: number) => `${n} ${n === 1 ? "schedule" : "schedules"}`,
        add: "Add",
        view: "View",
        addLabel: "Add Schedule",
        viewLabel: "View Schedules",
        /**
         * The sheet's first action (RFC 0019): it fills the form with the
         * project's Weekly Update as the server words it, made only on Create.
         */
        weeklyUpdate: "Weekly Update",
        name: "Name",
        when: "When",
        custom: "Custom",
        expression: "Cron expression",
        expressionHint: "Minute, hour, day, month and weekday, in UTC",
        agent: "Agent",
        text: "What to ask",
        create: "Create Schedule",
        paused: "Paused",
        failed: "The schedule could not be saved. Try again.",
      },
      slack: {
        /** Every link out of Humagen; Slack channels are the kind a project keeps today. */
        title: "External references",
        /** How many it links: "2 Slack channels". */
        count: (n: number) => `${n} ${n === 1 ? "channel" : "channels"}`,
        add: "Add",
        view: "View",
        addLabel: "Add External Reference",
        viewLabel: "View External References",
        client: "Slack app",
        channel: "Slack channel ID",
        channelHint: "Starts with C, or G for a private channel",
        invalid: "Use a Slack channel ID that starts with C or G.",
        noClients: "No Slack app is connected",
        /** Under No Slack app is connected: it opens Slack in Apps. */
        connect: "Connect Slack",
        link: "Link Channel",
        remove: "Remove",
        /** One link on the card: "#C0123 via Acme Slack". */
        via: (channel: string, client: string) => `#${channel} via ${client}`,
        removeLabel: (channel: string) => `Remove #${channel}`,
        failed: "The Slack channel could not be linked. Try again.",
        removeFailed: "The Slack channel could not be removed. Try again.",
      },
      visibility: {
        title: "Access",
        private: "Private",
        shared: "Shared",
        workspace: "Workspace",
        change: "Change",
        changeLabel: "Change Access",
        heading: "Who can see this project",
        /** Who owns it, after who can see it: "Owned by Ana", "Owned by Ana and Ben", "Owned by Ana and 2 others". */
        ownedBy: (names: string[]) =>
          names.length <= 2
            ? `Owned by ${names.join(" and ")}`
            : `Owned by ${names[0]} and ${names.length - 1} others`,
        /** An owner entry for everyone, or for a role's holders, inside Owned by. */
        everyone: "everyone",
        holders: (role: string) => `everyone who holds ${role}`,
      },
    },
    failed: {
      create: "The project could not be created. Try again.",
      save: "The project could not be saved. Try again.",
      delete: "The project could not be deleted.",
    },
    context: {
      preview: {
        title: "Turn preview",
        hint: "Saved context for the selected agent and optional channel. Instruction and inherited-note budgets are shared across the chain. Conversation history, retrieval and model limits depend on the turn.",
        agent: "Preview agent",
        channel: "Preview channel",
        submit: "Preview Turn",
        loading: "Loading",
        failed: "The turn preview could not be loaded.",
        available: "Available when named in the message",
        notSent: "Not sent",
        omitted: (n: number) => `${n} omitted`,
        previewOmitted: (n: number) => `${n} shortened in this preview only`,
        usage: (used: number, budget: number, unit: string) =>
          budget > 0
            ? `${used.toLocaleString()} / ${budget.toLocaleString()} ${unit}`
            : `${used.toLocaleString()} ${unit} | no additional cap`,
        kinds: {
          instructions: "Instructions",
          agent_instructions: "Agent instructions",
          channel: "Channel purpose",
          experts: "Experts",
          project_notes: "Project notes",
          ancestor_notes: "Notes from above",
          agent_notes: "Agent notes",
          knowledge: "Project knowledge source names",
          agent_knowledge: "Agent knowledge source names",
          agent_skills: "Default skill names",
          skills: "Skill names",
        },
      },
      instructions: "Instructions",
      instructionsHint:
        "Sent to every agent answering here and below, after the instructions of the projects above. An agent's own instructions win over these.",
      none: "No instructions.",
      save: "Save Instructions",
      saved: "Saved",
      inherited: "From above",
      inheritedHint:
        "What a turn here is also sent, read only. Change it on the project it comes from.",
      /** One project above, by its title: "From Field". */
      from: (title: string) => `From ${title}`,
      nothingAbove: "Nothing above this project sends anything yet.",
      notes: "Notes",
      noNotes: "No notes.",
      order:
        "A turn here is sent the workspace's instructions first, then each project's down to this one, then this project's notes, then the notes above it, nearest first, and then the agent's own.",
    },
    /** A project's knowledge sources, on its Context tab. */
    knowledge: {
      heading: "Knowledge",
      hint: "Workspace sources every run filed here or below is grounded in, besides its agent's own. At most 8.",
      none: "This project names no sources.",
      /** An owner with nothing to choose: the workspace has no sources yet. */
      noSources: "The workspace has no sources yet. Add one under Context to name it here.",
      add: "Add Source",
      /** Shown once 8 are named. */
      full: "That's 8, the most a project names. Remove one to add another.",
      save: "Save Knowledge",
      saved: "Saved",
      given: "What runs here are grounded in",
      givenHint:
        "This project's sources, then each project's above it, nearest first, each once. Read only. Change a source on the project it comes from.",
      noneGiven: "No project here or above names a source.",
      fromHere: "From this project",
      fromWorkspace: "From the workspace",
      /** A project above, by its title: "From Field engineering". */
      from: (title: string) => `From ${title}`,
      managed: "The platform file sets these sources. They can't be changed here.",
      stale:
        "Someone changed this project since you opened it. Its latest sources are shown now. Make your change again.",
      failed: "The sources could not be saved.",
      readFailed: "The sources could not be read.",
    },
  },
  /** Channels and shared threads: where people and agents work together in a project. */
  /** An item people pointed at: a PR, an issue, a Slack thread, a URL. */
  items: {
    kind: (kind: string) =>
      kind === "github"
        ? "GitHub"
        : kind === "slack"
          ? "Slack"
          : kind === "url"
            ? "Web page"
            : kind === "schedule"
              ? "Schedule"
              : "Item",
    sessions: "Sessions",
    noSessions: "No sessions yet",
    /** Places that mentioned the item: a pasted link, a permalink, "#243". */
    backlinks: "Also discussed in",
    /** The header's link to the session's item. */
    open: "Item",
  },
  /** Where a session started, as the Sessions list filters it. */
  places: {
    label: "Session place",
    any: "All places",
    slack: "Slack",
    github: "GitHub",
    schedule: "Scheduled",
    console: "Console",
    item: (label: string) => `On ${label}`,
    clearItem: "Clear Item",
  },
  /** A session's Details panel: its agents, outputs, where it ran, and what it used. */
  details: {
    title: "Details",
    /** The header's Details button, with how many calls are running or waiting. */
    open: (n: number) => (n ? `Details, ${n} working` : "Details"),
    working: (agents: number, tools: number) =>
      [
        "Working",
        agents ? `${agents} ${agents === 1 ? "agent" : "agents"}` : "",
        tools ? `${tools} ${tools === 1 ? "tool" : "tools"}` : "",
      ]
        .filter(Boolean)
        .join(" · "),
    waiting: "Waiting for you",
    agents: "Agents",
    calls: (n: number) => `${n} ${n === 1 ? "call" : "calls"}`,
    outputs: "Outputs",
    environment: "Environment",
    usedTitle: "Used in this session",
    used: {
      origin: "Origin",
      uploads: "Uploads",
      connections: "Connections",
      knowledge: "Knowledge",
      context: "Context",
      web: "Web",
      memory: "Memory",
    },
    read: "Read",
    wrote: "Wrote",
    back: "Back",
    files: (n: number) => `${n} ${n === 1 ? "file" : "files"}`,
  },
  /**
   * The session panel's own sections and the header's view controls
   * (SessionViews.tsx, SessionContext.tsx): where the session runs, how full
   * its context is, the connectors it may reach, what it made and changed.
   */
  sessionSelection: {
    start: "Select Sessions",
    actions: "Session selection",
    more: "More selection actions",
    selectLoaded: "Select All Loaded",
    deselect: "Deselect All",
    selected: (n: number) => `${n} selected`,
    select: (title: string) => `Select ${title}`,
    archive: "Archive",
    pin: (n: number) => `Pin ${n}`,
    move: (n: number) => `Move ${n} to Project`,
    remove: (n: number) => `Request Deletion for ${n}`,
    /** Stop the selected sessions that have work running. */
    stop: (n: number) => `Stop ${n}`,
    confirmDelete: "Request Deletion",
    deletionApproval:
      "An administrator must approve these deletion requests. The selected sessions will be archived while they wait.",
    cancel: "Cancel",
    done: "Done",
    undo: "Undo",
    updating: "Updating sessions…",
    failed: (n: number, reason: string) =>
      `${n} could not be updated.${reason ? ` ${reason}` : ""}`,
    result: {
      archive: (n: number) => `Archived ${n} for you.`,
      restore: (n: number) => `Restored ${n}.`,
      pin: (n: number) => `Pinned ${n}.`,
      move: (n: number) => `Moved ${n}.`,
      delete: (n: number) => `Requested deletion for ${n}.`,
      /** Asked, not done: each row says Stopping until its runs have ended. */
      stop: (n: number) => `Asked ${n} to stop.`,
    },
  },
  sessionPanel: {
    /** The header's view controls. */
    views: "Session views",
    more: "More Views",
    actions: {
      label: "Session actions",
      start: "New Session",
      pin: "Pin",
      unpin: "Unpin",
      copyId: "Copy Session ID",
      copiedId: "Session ID copied",
      copyFailed: "Could not copy the session ID",
      manageEnvironments: "Manage Environments",
    },
    view: {
      details: "Details",
      computers: "Computers",
      terminal: "Terminal",
      changes: "Changes",
      browser: "Browser",
      files: "Files",
      artifacts: "Artifacts",
      background: "Background Tasks",
    },
    /** Environment. */
    sandbox: "Sandbox",
    sandboxState: {
      isolated: "Isolated",
      host: "On this server",
      none: "Not started",
      unreachable: "Unreachable",
      loading: "Checking",
    },
    sandboxHint: {
      none: "Starts when a tool needs it",
      unreachable: "Could not be reached",
    },
    retry: "Try Again",
    openTerminal: "Open Terminal",
    files: "Files",
    browser: "Browser",
    repo: (repo: string) => repo,
    /** A session's repository in its latest run's sandbox: the commit it was checked out at, or why it was not. */
    checkedOut: (commit: string) => `Checked out at ${commit.slice(0, 7)}`,
    notCheckedOut: (reason: string) => `Not checked out: ${reason}`,
    pinnedTo: (ref: string) => `Pinned to ${ref}`,
    branch: "Branch",
    /** Context. */
    context: "Context",
    contextOf: (percent: number) => `${percent}%`,
    contextNone: "Not reported",
    repositoryGuidance: {
      title: "Repository guidance",
      ref: (repository: string, ref: string) => `${repository} @ ${ref}`,
      source: "Repository file",
      cut: "Cut",
      notSent: "Not sent",
      offered: "Offered skills",
    },
    contextRows: {
      window: "Window",
      model: "Model",
      prompt: "Prompt",
      cached: "Cached",
      output: "Output",
      calls: "Model calls",
      cost: "Cost",
    },
    contextLeft: (tokens: string) => `${tokens} tokens remaining`,
    contextUsed: (used: string, window: string) => `${used} of ${window} tokens`,
    /** A context size with no window to measure it against. */
    contextNoWindow: (used: string) => `${used} tokens · window unknown`,
    contextTokens: (used: string) => `${used} tokens`,
    contextCalls: (calls: number, shown: string) => `${shown} ${calls === 1 ? "call" : "calls"}`,
    contextUnreported: "Token count not reported",
    /** The Context row opened: the latest context an agent reported, and whose. */
    contextLatest: (agent?: string) =>
      agent ? `Latest reported context · @${agent}` : "Latest reported context",
    /** The session's usage, from the server's report; partial when the report was cut. Visible answers when there is no report. */
    usageTitle: {
      full: "Session usage",
      partial: "Session usage (partial)",
      visible: "Visible answers",
    },
    usageUnavailable: "Session usage unavailable.",
    agentsCapped: (max: number) => `Up to ${max} agents shown.`,
    /** A row whose value the panel is still reading. */
    checking: "Checking…",
    /** The working files shared by the session, and their size. */
    workingFiles: "Working files",
    bytes: (bytes: string) => `${bytes} bytes`,
    /** The Sandbox row opened: how this session's tools are isolated. */
    isolation: {
      isolated:
        "Each run gets its own sandbox instance. Session files can carry over between runs.",
      shared: "Tools run in a directory on the server. This session has no isolated instance.",
      checking: "Checking the session runtime…",
      unknown: "Isolation could not be verified.",
    },
    /** Memory: what this session keeps for every agent answering in it. */
    memory: "Memory",
    memoryEmpty: "Nothing kept yet",
    memoryPlaceholder: "Add a note",
    memoryAdd: "Keep",
    memoryProposed: "Proposed",
    memoryApprove: "Approve",
    memoryRemove: "Remove",
    memoryDiscard: "Discard",
    memoryFailed: "Memory could not be read.",
    memorySaveFailed: "That change was not kept. Try again.",
    memoryCount: (n: number) => `${n} kept`,
    /** Under Memory's title: who reads the notes, and that a proposal waits. */
    memoryHint: "Agents answering here receive kept notes. Proposals need approval.",
    /** Over the usage each agent reported for itself. */
    contextByAgent: "Each agent’s own calls",
    /** Connectors. */
    connectors: "Connectors",
    connected: (n: number) => `${n} connected`,
    connectorUsed: "Used here",
    connectorReady: "Connected",
    connectorOff: "Not connected",
    manageConnectors: "Manage Connectors",
    connectorsFailed: "Connectors could not be read.",
    /** Where the session is attached: the Slack thread it is, and the posts, issues and pull requests it made or follows. */
    attached: "Attached to",
    slackThread: "Slack thread",
    /** Outputs and changes. */
    outputs: "Outputs",
    artifact: "Artifact",
    changes: "Changes",
    filesChanged: (n: number) => `${n} ${n === 1 ? "file" : "files"} changed`,
    pull: (repo: string, n: number) => `${repo.split("/").pop() ?? repo} #${n}`,
    ci: {
      failing: (n: number) => `${n} failing`,
      running: "Running",
      passing: "Passing",
      none: "No checks",
      unknown: "CI unavailable",
    },
    openOnGitHub: (what: string) => `Open ${what} on GitHub`,
    showMore: (n: number) => `Show ${n} More`,
    /** What the session was set up with before its first message. */
    image: "Image",
    imageSub: (ref: string, sandbox: string) => [ref, sandbox].filter(Boolean).join(" · "),
    manageImages: "Manage environments",
    chosenRepo: "Chosen repository",
    /** The header's Terminal and Browser, when they cannot open, and why. */
    unavailable: {
      terminalHost:
        "No terminal here: this deployment runs tools on the server, with no sandbox to open one in",
      terminalUnreachable: "No terminal now: the sandbox could not be reached",
      browser: "No browser: this session's agent has none",
      browserUnknown: "No browser now: it could not be checked",
    },
    starting: "Starting environment…",
    started: "Environment ready",
    startFailed: (why: string) => `The environment could not start: ${why}`,
    /** Where it started, which replaced the header's Item link. */
    startedIn: "Started in",
    otherSessions: "Other Sessions Here",
    /** Expanding a section. */
    expand: (what: string) => `Show ${what}`,
    collapse: (what: string) => `Hide ${what}`,
  },
  /**
   * A new session's setup in the composer's plus menu (SettingsMenu.tsx):
   * where its tools run, and the repositories it works in.
   */
  sessionSetup: {
    image: "Environment",
    defaultImage: "Default",
    /** The default image, said on the control under the composer and on Details' Image row. */
    defaultImageValue: "Default image",
    defaultHint: (ref: string) => (ref ? `Everyone's · ${ref}` : "Everyone's"),
    checking: "Checking",
    failed: "Failed",
    manage: "Manage environments",
  },
  /** Settings → Images: the images a workspace's sessions may run in. */
  images: {
    title: "Environments",
    empty: "No custom environments yet",
    add: "New environment",
    edit: "Edit Environment",
    editNamed: (name: string) => `Edit ${name}`,
    description: "Description",
    save: "Save Changes",
    saveFailed: "The environment could not be updated.",
    newSessionDefaults: "Repository defaults apply to new sessions.",
    scriptFile: "Choose Script File",
    scriptReadFailed: "Could not read the setup script.",
    scriptTooLarge: "Choose a script no larger than 16 KB.",
    name: "Name",
    namePlaceholder: "Agent tools",
    ref: "Image",
    refHint: (registries: string) => `From ${registries}. Pinned to its digest when it is checked.`,
    credential: "Pull credential",
    credentialHint: "user:token, for a private image. Kept apart and never shown again.",
    lifecycle: "Sandboxes start when needed. Cached image layers stay on the host for reuse.",
    status: { checking: "Checking", ready: "Ready", failed: "Failed" },
    /** A ready image being checked again: sessions still run it. */
    rechecking: "Checking for update",
    /** Why a ready image's latest check failed; it runs the digest it had. */
    stillRuns: (problem: string) =>
      `Last check failed: ${problem}. Sessions still run it as pinned.`,
    checkAgain: "Check for update",
    updateHint:
      "Use the latest verified image for the next run. Conversation history and saved workspace files stay with the session.",
    remove: "Remove",
    off: "No workspace image registry is configured.",
    defaultRow: "Platform default",
    defaultSub: (ref: string) => ref,
    pinned: (digest: string) => `Pinned ${digest}`,
  },

  computers: {
    mine: "My computers",
    add: "New Computer",
    empty: "Start a private computer",
    private: "Only you can connect. Computer activity stays out of the conversation.",
    shared:
      "Tabs on this computer share files, browser sign-ins and one display. Start another computer to keep them separate.",
    agent: "Allow this side thread’s agent to run commands",
    agentRisk:
      "Commands can access files and signed-in browsers on this computer. Only grant access for trusted tasks. Stop the computer to revoke access.",
    agentOn: "Agent access",
    agentUse: "Give this ID to a shell-enabled agent. You approve each command before it runs.",
    privateWork: "For help from an agent, start a side thread and create a computer there.",
    name: "Computer name",
    environment: "Environment",
    selected: "Session environment",
    size: "Machine size",
    standard: "Deployment default",
    resources: (name: string, cpu: number, memory: number, disk: number, pids: number) =>
      `${name} · ${cpu} CPU · ${memory} MiB RAM · ${disk} MiB scratch · ${pids} processes`,
    isolation:
      "Each computer starts with its own files and processes. They are deleted when you stop the computer or after one hour.",
    expiry: (date: string) => `Expires ${date}`,
    limit: "Stop a computer before starting another.",
    start: "Start Computer",
    starting: "Starting…",
    stop: "Stop Computer",
    stopping: "Stopping…",
    confirm: (name: string) => `Stop ${name} and delete its files, windows and processes?`,
    cancel: "Cancel",
    unknown: "This computer is no longer available.",
    manage: "My Computers",
    retry: "Try Again",
    failed: "Could not reach the computer.",
    restricted: "Only people who can post in this session can start a computer.",
    settings: "Overview",
    newTab: "Open a Tab",
    close: (label: string) => `Close ${label}`,
    refresh: "Refresh Computers",
    tab: { desktop: "Desktop", browser: "Browser", terminal: "Terminal", ssh: "SSH Connection" },
    connected: "Connected",
    connecting: "Connecting…",
    disconnected: "Disconnected. Check that your environment supports this connection.",
    reconnect: "Reconnect",
    release: "Shift + Escape releases the keyboard.",
    sshHelp:
      "Install humagen-ssh. Set HUMAGEN_URL to this server and supply your credentials securely through HUMAGEN_TOKEN or HUMAGEN_COOKIE_FILE.",
    sshMissing: "SSH is unavailable on this computer.",
    copy: "Copy",
    copied: "Copied",
    copyError: "Could not copy. Select the text to copy it.",
  },
  /**
   * The session's workbench: the tabs of the pane Details opens, and what a
   * person did by hand in them, which they can choose to share
   * (docs/architecture/workbench.md).
   */
  workbench: {
    tabs: "Workbench",
    coordination: {
      title: "Who coordinates",
      default: "Workspace default",
      hint: "Gathers context for untagged requests and calls the specialists it needs.",
      specialists: "Specialist threads",
      /** Where the agent that answers the session is set, a Tag beside it (RFC 0019). */
      from: {
        thread: "This session",
        client: "App default",
        project: "Project default",
        workspace: "Workspace default",
        entry: "Built-in",
      },
    },
    tab: {
      details: "Details",
      computers: "Computers",
      browser: "Browser",
      terminal: "Terminal",
      changes: "Changes",
    },
    expand: "Expand Workbench",
    collapse: "Show Conversation",
    byHand: {
      /** The list above the composer. */
      pending: (n: number) => (n === 1 ? "1 activity to review" : `${n} activities to review`),
      select: (summary: string) => `Include in message: ${summary}`,
      include: "Include in Message",
      selected: "Selected",
      review: (n: number) =>
        n === 0
          ? "Open an item to review it. Only selected items go to this conversation."
          : `${n} selected for everyone in this conversation. Check for private details before sending.`,
      source: {
        terminal: "Terminal",
        browser: "Browser",
        files: "Files",
        changes: "Changes",
        other: "Other",
      },
      remove: (summary: string) => `Remove: ${summary}`,
      clear: "Clear All",
      /** Above the newest few, when the list holds more than it shows. */
      earlier: (n: number) => `Show ${n} Earlier`,
      fewer: "Show Fewer",
      /** On a line whose detail the next message has no room for. */
      rowBare: "Goes without its detail, which does not fit",
      /** On a line the next message has no room for at all. */
      rowLater: "Does not fit in this message",
      /** Under the list when some lines go without their detail. */
      bare: (n: number) =>
        n === 1
          ? "1 goes without its detail, to fit in your next message. Remove others to send it in full."
          : `${n} go without their detail, to fit in your next message. Remove others to send them in full.`,
      /** Under the list when it was full and the oldest were dropped. */
      dropped: (n: number, max: number) =>
        n === 1
          ? `The list holds ${max}. The oldest 1 was dropped and will not be sent.`
          : `The list holds ${max}. The oldest ${n} were dropped and will not be sent.`,
      /** Under the list when the next message cannot carry all of it. */
      overflow: (n: number) =>
        n === 1
          ? "1 does not fit in this message. Select it again to send later."
          : `${n} do not fit in this message. Select them again to send later.`,
      /** In a thread, the collapsed line on a message that carried some. */
      did: (n: number, mine: boolean) =>
        `${mine ? "You did" : "Did"} ${n} ${n === 1 ? "thing" : "things"} by hand`,
      omitted: (n: number) => `${n} more did not fit in this message.`,
    },
  },
  // Each workbench tab keeps its own words in its own block below, so two
  // tabs never change the same lines. Only the tab's own change edits its block.
  /** The Browser tab (WorkbenchBrowser.tsx). */
  workbenchBrowser: {
    side: "The workspace browser is unavailable in a private side thread.",
    sharedWarning:
      "This workspace browser is shared across sessions. Use a private computer to sign in.",
    /** The card under an answer that used the browser. It opens the tab. */
    card: {
      title: "Browser",
      open: "Open Browser",
      steps: (n: number) => (n === 1 ? "1 step" : `${n} steps`),
      /** Where the browser runs: the tool provider it is reached through. */
      on: (provider: string) => `on ${provider}`,
      working: "Working",
      thumbnail: "The latest screenshot",
    },
    /** What the agent did at one step, from its tool call. */
    step: {
      navigate: (url: string) => `Went to ${url}`,
      back: "Went back",
      click: (what: string) => `Clicked ${what}`,
      type: (what: string) => `Typed into ${what}`,
      fill: "Filled in a form",
      press: (key: string) => `Pressed ${key}`,
      screenshot: "Took a screenshot",
      snapshot: "Read the page",
      tabs: "Changed tabs",
      wait: "Waited for the page",
      resize: "Resized the window",
      dialog: "Answered a dialog",
      close: "Closed the page",
      computer: (action: string) => `Computer: ${action}`,
      other: (tool: string) => tool,
      thePage: "the page",
    },
    failed: "Failed",
    running: "Running",
    /** The list of what the agent did. */
    steps: "What the agent did",
    stepOf: (n: number, total: number) => `Step ${n} of ${total}`,
    earlier: "Earlier Step",
    later: "Later Step",
    goThere: "Go To This Address",
    /** Nothing was done in a browser in this session. */
    none: "No browser work in this session",
    ask: "Ask For Browser Work",
    askSeed: "Use the browser to ",
    toDetails: "Back To Details",
    /** The page as it is now. */
    page: "The page now",
    untitled: "Untitled page",
    noShot: "No screenshot yet",
    look: "Take Screenshot",
    refresh: "Refresh",
    back: "Back",
    address: "Address",
    addressHint: "https://",
    go: "Go",
    working: "Working in the browser",
    /** On the screenshot: pick what to act on. */
    screenshot: (title: string) => `Screenshot of ${title}`,
    pick: "Pick something on the page to click or type into",
    elements: "On this page",
    element: (role: string, name: string) => (name ? `${role} "${name}"` : role),
    moreElements: (n: number) => `${n} more are not listed`,
    selected: "Selected",
    click: "Click",
    typeInto: (what: string) => `Text for ${what}`,
    type: "Type",
    submit: "Press Enter after",
    cancel: "Cancel",
    /** Screenshots this console took, newest first. */
    shots: "Screenshots taken here",
    shotOf: (when: string, what: string) => `${when}: ${what}`,
    latest: "Latest",
    /** Why the page cannot be opened from here. */
    noControl: "This session's browser cannot be opened from here",
    notKept: "Screenshots the agent took are not kept",
    /** An action's answer never arrived. */
    cut: "No answer arrived, so this may or may not have happened. Take a screenshot to see the page as it is.",
    /** What a person did, as their next message says it. */
    did: {
      look: "Took a screenshot",
      navigate: (url: string) => `Went to ${url} in the browser`,
      back: (url: string) =>
        url ? `Went back in the browser, to ${url}` : "Went back in the browser",
      click: (what: string, page: string) => `Clicked ${what} on ${page}`,
      type: (n: number, what: string, submit: boolean) =>
        `Typed ${n} ${n === 1 ? "character" : "characters"} into ${what}${submit ? " and pressed Enter" : ""}`,
      press: (key: string) => `Pressed ${key} in the browser`,
      failed: (what: string, why: string) => `Tried in the browser, and it failed: ${what}. ${why}`,
      /** The answer never arrived, so nobody knows whether it was done. */
      unknown: (what: string) =>
        `Tried in the browser, outcome unknown (no answer arrived, so it may or may not have happened): ${what}`,
      page: (title: string, url: string) =>
        [title && `Page: ${title}`, url].filter(Boolean).join("\n"),
    },
  },
  /** The Terminal tab (WorkbenchTerminal.tsx). */
  workbenchTerminal: {
    /** The log's name, for assistive technology. */
    log: "Commands run in this session",
    /** Who ran a command. */
    you: "You",
    agent: "Agent",
    /** How a command came out. */
    state: {
      queued: "Queued",
      running: "Running",
      waiting: "Waiting for approval",
      exited: (code: number) => `Exit ${code}`,
      done: "Done",
      failed: "Did not run",
      denied: "Not run",
      stopped: "Stopped",
      timed_out: "Stopped at the time limit",
    },
    /** One command's name, for assistive technology. */
    entry: (who: string, command: string, state: string) => `${who} ran ${command}: ${state}`,
    hidden: "A command you may not read",
    cut: "Earlier output was cut.",
    noOutput: "No output.",
    showAll: (lines: number) => `Show All ${lines} Lines`,
    showLess: "Show Less",
    changed: (files: string) => `Changed: ${files}`,
    removed: (path: string) => `${path} (removed)`,
    notKept: (n: number) => (n === 1 ? "1 change was not kept." : `${n} changes were not kept.`),
    /** No command has run. */
    empty: "No commands yet",
    toDetails: "Open Details",
    /** The reader's own command line. */
    input: "Command",
    placeholder: "Enter a command",
    run: "Run",
    /** Under the command line. A command leaves nothing behind but its files. */
    fresh: "Each command starts a new sh process in session files. No network. Up to 15 seconds.",
    staging:
      "Review the command and output above the composer. Select it to include it in your message.",
    staged: "For review",
    removeStaged: "Remove from review",
    checkFailed: "Could not check terminal access.",
    busy: "You can run a command when the agents are not working.",
    /** Said aloud when the reader's command ends. */
    ended: (state: string, lines: number) =>
      `${state}. ${lines === 1 ? "1 line" : `${lines} lines`} of output.`,
    failedToRun: "The command could not be run.",
    /** What goes with the reader's next message. */
    ran: (command: string, outcome: string) => `Ran ${command}: ${outcome}`,
    exit: (code: number) => `exit ${code}`,
    timedOut: "stopped at the 15 second limit",
  },
  /** A composer message that starts with "!": a command run in the session's sandbox (BangCommand.tsx). */
  bangCommand: {
    /** The hint while the draft starts with "!". */
    hint: "Runs in the session sandbox. Everyone in this session can read the command and output.",
    hintHome:
      "Starts a session and posts the command and output there. Everyone in the session can read them.",
    empty: "Type a command after !",
    /** A command runs alone: a file attached to it would be run as part of it. */
    withFiles: "A command runs alone. Remove the attached files to run it.",
    /** Where no command can run. Said in the hint, and again when it is sent. */
    noSandbox: "Commands cannot run here: this deployment has no isolated sandbox.",
    /** The command block in the conversation. */
    label: (who: string, command: string) => `${who} ran ${command}`,
    you: "You",
    ran: "ran a command",
    exited: (code: number) => `Exit ${code}`,
    timedOut: "Stopped at the 15 second limit",
    cut: "Earlier output was cut.",
    noOutput: "No output.",
    showAll: (lines: number) => `Show All ${lines} Lines`,
    showLess: "Show Less",
  },
  /** The Changes tab (WorkbenchChanges.tsx). */
  workbenchChanges: {
    empty: "No changes yet",
    openFiles: "Open Files",
    failed: "The changes could not be read.",
    retry: "Try Again",
    refresh: "Refresh",
    list: "Files this session changed",
    state: { added: "Added", changed: "Changed", removed: "Removed" },
    by: (agent: string) => `by ${agent}`,
    linesAdded: (count: number) => `${count} ${count === 1 ? "line" : "lines"} added`,
    linesRemoved: (count: number) => `${count} ${count === 1 ? "line" : "lines"} removed`,
    conflict: "A run's change to this file was not copied back.",
    partial: "Older runs are not listed.",
    compare: "Compare",
    compareAll: "Whole File",
    compareLast: "Last Change",
    noEarlier: "No earlier text is kept. Every line shows as added.",
    same: "No lines differ.",
    gone: "Removed. Its text was not kept.",
    binary: (size: string) => `Binary file, ${size}. Nothing to compare as text.`,
    large: (size: string) => `Large file, ${size}.`,
    compareAnyway: "Compare Anyway",
    unreadable: "This file could not be read.",
    diffFor: (path: string) => `Changes to ${path}`,
    oldLine: "Old line",
    newLine: "New line",
    change: "Change",
    text: "Text",
    lineAdded: "Added",
    lineRemoved: "Removed",
    fold: (count: number) => `${count} unchanged ${count === 1 ? "line" : "lines"}`,
    more: "Show More Lines",
    truncated: "The comparison is cut here.",
    edit: "Edit File",
    /** A file with no text to compare: its preview in the Workspace pane, and the file itself. */
    open: "Open File",
    download: "Download File",
    restore: "Restore Earlier Text",
    remove: "Delete File",
    confirmRestore: (path: string) => `Put ${path} back to its text before the last change?`,
    confirmRemove: (path: string) => `Delete ${path} from the session's files?`,
    keep: "Keep It",
    restored: "Restored",
    removed: "Deleted",
    stale: "The file changed. It was read again.",
    actionFailed: "That did not work. Nothing was changed.",
    recordRestored: (path: string, added: number, removed: number) =>
      `Discarded the last change to ${path}: restored its earlier text (${added} lines added, ${removed} removed)`,
    recordRemoved: (path: string, lines?: number) =>
      lines === undefined
        ? `Discarded ${path}: deleted the file`
        : `Discarded ${path}: deleted the file (${lines} ${lines === 1 ? "line" : "lines"})`,
    recordEdited: (path: string, added: number, removed: number) =>
      `Edited ${path}: ${added} ${added === 1 ? "line" : "lines"} added, ${removed} removed`,
    recordCreated: (path: string, lines: number) =>
      `Created ${path} (${lines} ${lines === 1 ? "line" : "lines"})`,
    recordDeleted: (path: string) => `Deleted ${path}`,
  },
  /** The control that returns to the end of a thread or of an answer's activity, named by what is there. */
  /** The composer that floats over a conversation: its keys, its two levels of Stop, its footer and usage. */
  dock: {
    sendNow: "Send now",
    /** Send's tooltip: how to send and add a line, and what the keys do while an agent works. */
    sendHint: (mac: boolean) =>
      mac
        ? "Send (↵). Shift+↵ adds a line. While an agent works, ↵ queues and ⌘↵ sends now"
        : "Send (Enter). Shift+Enter adds a line. While an agent works, Enter queues and Ctrl+Enter sends now",
    /** The composer's Stop: everything running in the session. */
    stopAll: "Stop",
    stopAllLabel: "Stop everything running in this session",
    stopAllHint: "Stop everything running in this session",
    stoppingAll: "Stopping everything in this session",
    stopAllFailed: "Some of the work could not be stopped. Try Stop again.",
    /** One running item's own Stop: an agent, a call to another agent, a step or background work. */
    stop: "Stop",
    stopping: "Stopping",
    stopped: "Stopped",
    stopLabel: (what: string) => `Stop ${what}`,
    stoppingLabel: (what: string) => `Stopping ${what}`,
    stoppedLabel: (what: string) => `${what} stopped`,
    backgroundWork: (kind: string, text: string) => `the ${kind} "${text}"`,
    /** The footer under the composer: the approval mode, the AI notice and the usage ring. */
    footer: "Session details",
    settings: "Session settings",
    more: "More session controls",
    /** The line under a composer. {name} is the product's name. */
    aiNotice: "{name} is AI and can make mistakes.",
    aiNoticeShort: "AI can make mistakes.",
    /** The link at the end of that line, to the workspace's page of terms. */
    terms: "Terms",
    usage: {
      open: "Usage",
      ring: (what: string, pct: number) => `${what}: ${pct}% used. Open usage`,
      ringIdle: "Usage. Open usage",
      context: "Context",
      title: "Usage",
      /** Which model the context is on. */
      model: "Model",
      contextUsed: (tokens: string, window: string) => `${tokens} of ${window} tokens`,
      spent: "Spent so far",
      tokens: "Tokens so far",
      tokenCount: (tokens: string) => `${tokens} tokens`,
      runs: (n: number) => (n === 1 ? "1 run" : `${n} runs`),
      topAgents: "Most used by",
      atLeast: "At least this much: the oldest runs were not counted.",
      nothingYet: "Nothing used yet.",
      limits: "Limits",
      noLimits: "None set",
      limitsHidden: "Shown to people who can read billing",
      resets: (when: string) => `Resets ${when}`,
      failed: "Usage could not be read.",
      retry: "Retry",
      loading: "Loading usage",
      near: (what: string) => `Near the ${what} limit`,
      over: (what: string, when: string) =>
        `${what} is used up. New runs are blocked until ${when}.`,
      overApprove: (what: string, when: string) =>
        `${what} is used up. New runs need approval until ${when}.`,
      measure: {
        runs: "Runs",
        tokens: "Tokens",
        spend: "Spend",
        concurrent: "Running at once",
      } as Record<"runs" | "tokens" | "spend" | "concurrent", string>,
      period: { day: "Daily", month: "Monthly" } as Record<"day" | "month", string>,
      scope: {
        tenant: "Workspace",
        project: "Project",
        agent: "Agent",
        client: "Client",
      } as Record<"tenant" | "project" | "agent" | "client", string>,
    },
  },
  latest: {
    jump: "Jump to latest",
    /** An answer is still being written out of view. */
    working: "Jump to latest, answer in progress",
    /** Something arrived out of view and has not been seen. */
    unseen: "Jump to latest, new content",
  },
  /**
   * Supervising work from where it is listed: Stop on a session's row and on
   * an Active runs row, what a session waits on, a failed answer's next
   * action, the note a Decline carries and where new messages start.
   */
  supervision: {
    /** A session's own Stop, in its row's ⋯. */
    stop: "Stop",
    stopping: "Stopping",
    stopLabel: (title: string) => `Stop ${title}`,
    /** A listed session's ⋯, by its title. */
    moreFor: (title: string) => `More for ${title}`,
    /** A Stop the run ledger has not recorded the end of within a minute. */
    stopDelayed: "It has not stopped yet. Try Stop again.",
    stopFailed: (reason: string) =>
      reason ? `It could not be stopped: ${reason}` : "It could not be stopped. Try Stop again.",
    /** A session in a list that waits on the reader: the status, then what for. */
    needsYou: "Needs you",
    needsYouFor: (what: string, kind?: "approval" | "question") =>
      !what ? "" : kind === "approval" ? `approve ${what}` : what,
    /** The Sessions list's state filter, past the states the server names. */
    filters: { needsYou: "Needs you", stopped: "Stopped" },
    /** A failed answer's next action, offered to a person who may take it. */
    fix: {
      providers: "Open Model Providers",
      limits: "Open Limits",
      apps: "Open Apps",
      access: "Open Agent Access",
      /** For a reader who cannot fix a model provider: tell the workspace's admins (`POST /api/v1/me/tell-admin`). */
      tellAdmin: "Tell an Admin",
      told: "The admins were told.",
      ready: "Agents can answer now. Try again.",
      tellFailed: "The admins could not be told. Try again.",
    },
    /** The boundary after this session’s saved read mark. */
    newSince: "New messages",
    /** The note a Decline carries to the agent: what to do instead. Empty declines with none. */
    declineNote: "What should it do instead? (optional)",
    /** Where an alert came from, by its kind, in plain words. */
    alertSources: {
      run_failed: "Failed run",
      failure_rate: "Failure rate",
      slow_run: "Slow run",
      eval_below: "Eval score",
      eval: "Answer checks",
      spend: "Spend",
      budget: "Spending limit",
      session: "Session",
      mention: "Mention",
      source: "Knowledge source",
      approval: "Approval",
      clarification: "Question",
      failure: "Failure",
      operation: "Operation",
      alert: "Alert",
      connection: "Connection",
      knowledge: "Knowledge",
      suggestion: "Suggestion",
    } as Record<string, string>,
  },
  /** A message's references and the work under it: its origin, what it read and touched, what it delegated. */
  trace: {
    /** The section in Details that collects every message's references. */
    references: "References",
    delegatedTo: (agents: string) => `Delegated to ${agents}`,
    /** Under an answer more than one agent worked on: it opens the response's activity in Details. */
    viewActivity: "View activity",
    agents: (n: number) => `${n} agents`,
    /** Every run behind a response, flat, in Details and on a focused message. */
    activity: "Activity",
    /** On a call that does not wait: the agent carries on by itself and answers later. */
    delegated: "Delegated",
    asked: "Asked",
    /** In Details: how long the response worked and how much it brought in. */
    worked: (time: string, agents: number, tools: number) =>
      [
        `Worked ${time}`,
        agents ? `${agents} ${agents === 1 ? "agent" : "agents"}` : "",
        tools ? `${tools} ${tools === 1 ? "tool" : "tools"}` : "",
      ]
        .filter(Boolean)
        .join(" · "),
    working: (time: string) => `Working ${time}`,
    /** How a response that did not finish ended, once, in plain words. */
    stoppedAfter: (time: string, unfinished: number, agents: number) =>
      agents
        ? `Stopped after ${time} · ${unfinished} of ${agents} ${agents === 1 ? "agent" : "agents"} unfinished`
        : `Stopped after ${time}`,
    failedAfter: (time: string, unfinished: number, agents: number) =>
      agents
        ? `Failed after ${time} · ${unfinished} of ${agents} ${agents === 1 ? "agent" : "agents"} unfinished`
        : `Failed after ${time}`,
    thinking: "Thinking",
    input: "Input",
    result: "Result",
    /** A tool result that is a graph, drawn in its call. */
    graph: {
      label: (nodes: number, edges: number) =>
        `Graph of ${nodes} ${nodes === 1 ? "node" : "nodes"} and ${edges} ${edges === 1 ? "link" : "links"}`,
      bestPath: "Best path",
      more: (n: number) => `${n} more ${n === 1 ? "step" : "steps"} not shown`,
      /** A node's hover title: its name, and its kind when it has one. */
      node: (label: string, kind: string) => (kind ? `${label} (${kind})` : label),
      /** An edge's hover title: what it says of its two ends. */
      edge: (from: string, relation: string, to: string) =>
        relation ? `${from} ${relation} ${to}` : `${from} and ${to}`,
      open: "Open the full graph",
    },
    privateSteps: (n: number) => `${n} private ${n === 1 ? "step" : "steps"}`,
    approve: "Approve",
    deny: "Deny",
    answerFailed: "That answer was not taken. Try again.",
    answerSent: "Answer sent",
    yourReply: "Your reply",
    send: "Send",
    status: {
      queued: "Queued",
      running: "Working",
      awaiting_approval: "Waiting for approval",
      awaiting_input: "Waiting for a reply",
      done: "Done",
      error: "Failed",
      denied: "Denied",
      stopped: "Stopped",
    },
    focus: (agent: string) => `Open ${agent}'s message on its own`,
    message: "Message",
    messageBy: (agent: string) => `${agent}'s message`,
    breadcrumb: "Where this message sits",
    root: "Session",
    notFound: "This message could not be found.",
    picked: (reason: string) => `Picked: ${reason}`,
    failedTool: (tool: string) => `${tool} failed`,
    decided: {
      allow: "Approved",
      deny: "Denied",
      ask: "Waiting for",
    },
    by: (who: string) => `by ${who}`,
    /** Where a session started, in its header. */
    place: {
      label: "Started in",
      openIn: (where: string) => `Open in ${where}`,
      openSchedule: "Open schedule",
      /** Who sent the root message. */
      from: (who: string) => `from ${who}`,
    },
    /** Who can read the session where it started. */
    audience: {
      label: "Audience",
      dm: "Direct message",
      /** A Slack channel whose kind the platform has not said. */
      channel: "Slack channel",
      publicChannel: "Public channel",
      privateChannel: "Private channel",
      group: "Group DM",
      private: "Private",
      shared: "Shared",
    },
    /** A person's message in a session that started in Slack or GitHub, posted from the console instead. */
    postedFromWeb: "Posted from the web",
  },
  threads: {
    posted: (at: string) => `Posted ${at}`,
    /** A channel's title on its page: "#renewals". */
    channel: (name: string) => `#${name}`,
    channels: "Channels",
    channelsLede:
      "Each holds threads. Everyone who can see the project reads a shared one, and only the people in it a private one.",
    newChannel: "New Channel",
    createChannel: "Create Channel",
    archiveChannel: "Archive Channel",
    archived: "Archived",
    general: "Every project has general. It can't be archived.",
    channelForm: {
      heading: "New channel",
      name: "Name",
      nameHint: "Can't change later. Lower case letters, digits and dashes.",
      title: "Title (optional)",
      purpose: "Purpose (optional)",
      purposeHint: "Sent to every agent answering here.",
    },
    noChannels: "Only general so far.",
    /** A channel's page, when the project holds no channel by that name. The name wraps in the line under the title. */
    missingChannel: "No such channel",
    missingChannelHint: (name: string) =>
      `This project has no channel named #${name}. Its Channels tab lists the ones it has.`,
    /** A conversation the reader may not read reads as one that does not exist, as a project does. */
    missingTask: "No such conversation",
    /** A conversation that could not be read for a reason other than its not being there. */
    readFailed: "This conversation could not be read. Reload to try again.",
    /** A channel bound to Slack, in its row: which app, and which Slack channel. */
    boundTo: (client: string, slackChannel: string) =>
      `In Slack through ${client}, channel ${slackChannel}`,
    noThreads: "No threads here yet. Start one below.",
    /** Under a room or a channel, for a viewer of its project. */
    viewerOnly:
      "You can view this project. Its members post here; you answer what you're asked from your inbox.",
    moreThreads: "See More",
    /** Where a thread is, in its meta line: "Shared in Globex › #renewals". */
    sharedIn: (project: string, channel: string) => `Shared in ${project} › #${channel}`,
    /** A thread only the people in it read, in its meta line and its row. */
    private: "Private",
    /** The control that starts a private thread instead of a shared one. */
    startPrivate: "Private",
    privateHint: "Only the people in it read a private thread. Tagging a person invites them.",
    /** Who takes part, in the meta line. */
    participants: (n: number) => `${n} ${n === 1 ? "person" : "people"}`,
    startThread: "Ask anything",
    reply: "Reply",
    send: "Send",
    /** The control that posts a message no agent answers, unless it tags one. */
    postOnly: "Post Only",
    postOnlyHint: "Post for people to read. Only an agent you tag answers.",
    /** Under the composer: who answers a message that tags nobody. */
    answers: (agent: string) => `@${agent} answers untagged messages. Tag anyone with @.`,
    nobody: "Nobody answers untagged messages here. Tag an agent with @.",
    stale: (agent: string, why: string) =>
      `@${agent} answers untagged messages here, but ${why}. Tag an agent with @.`,
    /** What a message did, said once it is posted: people by handle, experts a role names as the role. */
    notified: (names: string[]) =>
      `Sent to ${names.map((n) => (n.startsWith("role:") ? n : `@${n}`)).join(", ")}.`,
    refused: (tag: string, why: string) => `${tag}: ${why}`,
    /** A question an agent asked of a person, shown still in the thread. */
    asks: (agent: string) => `${agent} asks`,
    /** A run's status, to someone its question is not for. */
    waitingOnOthers: "Waiting for an answer",
    /** Under a question, to someone it is not for: whom it is for. */
    questionFor: {
      experts: (topic: string) =>
        topic
          ? `This question is for the ${topic} experts.`
          : "This question is for this project's experts.",
      person: (handle: string) =>
        handle
          ? `This question is for @${handle}.`
          : "This question is for the person this run acts for.",
      answerers: (agent: string) => `This question is for the people who answer for ${agent}.`,
      /** A question for the experts where there are none goes to the owners of the nearest project that names any. project is absent when the reader may not see it, or it is the workspace. */
      owners: (project: string) =>
        project
          ? `This question is for the owners of ${project}.`
          : "This question is for the owners who answer for this project.",
      anyone: "You can read this question, but you can't answer it.",
      nobody: "Nobody can answer this question, because the rules of its run can't be read.",
    },
    /** A thread started in Slack, in its meta line. */
    inSlack: "Also in Slack",
    /** A message posted in Slack, beside when it was posted. */
    fromSlack: "From Slack",
    /** A message that came from a GitHub comment, beside when it was posted. */
    fromGitHub: "From GitHub",
    /** Under a message the console could not post to the channel it mirrors: each line ends with a link to that channel. */
    relay: {
      connect: "Saved here. Allow posting in Connected accounts to share in ",
      blocked: "Saved here only. Check access to ",
      uncertain: "Delivery uncertain. Check ",
      retry: "Retry Delivery",
    },
    /** A message an agent sent from another session, beside when it was posted. Opens that session for a reader who may read it. */
    fromSession: (agent: string) => `Sent by ${agent} from another session`,
    /** Beside a message posted while an agent worked: what it did to that work. */
    followup: {
      queued: "Queued until the current answer finishes",
      replaced: "Replaced the current answer",
      stopped: (reason: string) => (reason ? `Stopped: ${reason}` : "Stopped"),
    },
    answer: "Answer",
    answered: "Answered",
    /** An agent's answer, as a screen reader names it. */
    answeredBy: (agent: string) => `Answered by ${agent}`,
    more: "More session controls",
    typeahead: "People and agents to tag",
    /** The `/` command menu, as a screen reader names it. */
    commands: "Slash commands",
    /** What a `/` command is, on the right of its row. */
    commandKind: "Skill",
    /** Why a skill the message already names is greyed in the `/` menu. */
    commandNamed: "Already in this message",
    /** Ahead of the skills suggested for a draft that names none. */
    skillsSuggested: "Skills that may fit:",
    /** A suggested skill, as a screen reader names it: picking it writes it into the message. */
    pickSkill: (name: string) => `Use $${name}`,
    /** Why every other skill is greyed once a message names as many as it may. */
    commandLimit: (max: number) => `A message names at most ${max} skills`,
    /** A mention kind, as completion offers `@kind:`: its title, or what it is. */
    mentionKind: (kind: string, title?: string) => title || `Mention by ${kind}`,
    /** The chat bar's prompt in a conversation. Nothing runs until a message tags an agent. */
    message: "Reply",
    /** The same prompt while an agent works: what is sent waits for the current answer. */
    queueReply: "Queue a reply",
    /** The prompt once a draft mentions agents: whom it asks. */
    messageTo: (names: string[]) => `Message ${names.map((name) => `@${name}`).join(", ")}`,
    /** The control at the top of a private conversation that shares it in a project's channel. */
    share: "Share",
    shareTitle: "Share this conversation",
    placementLoading: "Reviewing the destination audience…",
    placementFailed: "The destination could not be reviewed. Try again.",
    placementRetry: "Review Destination",
    placementReview: "I reviewed the destination audience and everything being published.",
    placementContents: (audience: string, runs: number) =>
      `${audience}. ${runs} recorded ${runs === 1 ? "turn" : "turns"}.`,
    publicationSummary: "Reviewed Summary",
    publicationSummaryHint:
      "Write only the information this audience may read. The original conversation stays private; files, private source history and pending actions are not copied.",
    publishSummary: "Publish Summary",
    placementChanged:
      "The conversation or destination changed. Review the updated audience before publishing.",
    shareLede:
      "Everyone who can see the project reads it in the channel. Each person you add is told in their inbox; someone who can't see the project isn't added. Selected agents that can't answer there are taken off.",
    shareProject: "Project",
    /** Under the project, once an agent has run in the conversation. */
    shareProjectFixed: "The project can't change once an agent has answered here.",
    shareChannel: "Channel",
    /** A channel restricted to its members, as the Share dialog names it, and what sharing into one means in place of shareLede. */
    membersOnly: (channel: string) => `${channel} (members only)`,
    shareLedeMembers:
      "Only the channel's members read it there. Each person you add is told in their inbox; someone who isn't a member of the channel isn't added. Selected agents that can't answer there are taken off.",
    shareAdd: "People to add",
    shareAddHint: "Type a name or a handle",
    /** Once shared: who was told, and who the share named but did not add, each with the platform's reason. */
    sharedTold: (handles: string[]) =>
      handles.length === 0
        ? "Shared."
        : `Shared. ${handles.map((h) => `@${h}`).join(", ")} ${handles.length === 1 ? "was" : "were"} told in their inbox.`,
    /** People a share named but did not add, by why: they can't read the project, or for another reason. */
    notAdded: (cannotRead: string[], other: string[]) =>
      [
        cannotRead.length > 0
          ? `${cannotRead.map((h) => `@${h}`).join(", ")} can't see this project, so ${cannotRead.length === 1 ? "wasn't" : "weren't"} added.`
          : "",
        other.length > 0 ? `${other.map((h) => `@${h}`).join(", ")} couldn't be added.` : "",
      ]
        .filter(Boolean)
        .join(" "),
    /** The people picked to add, as a list. */
    shareAdding: "Adding",
    shareRemove: (handle: string) => `Remove @${handle}`,
    /** The server would not move it to another project: an agent has already run in it. */
    shareConflict:
      "An agent has already answered in this conversation, so it stays in its project. Share it there, in any of its channels.",
    shareFailed: "The conversation could not be shared. Try again.",
    /** The server would not move it to another channel: an agent has already run in it. */
    shareChannelFixed:
      "An agent has already answered in this conversation, so it stays in its channel.",
    /** Someone else changed the conversation since the page read it. */
    changedMeanwhile:
      "Someone changed this conversation just now. It shows as it is now; try again.",
    experts: (topic: string) => (topic ? `Experts on ${topic}` : "Every expert here"),
    olderTurns: "Show Earlier",
    failed: {
      post: "The message could not be posted. Try again.",
      channel: "The channel could not be created.",
    },
    /**
     * In Slack, privately, to someone the app's client maps to nobody, on any
     * message, command, shortcut or button: nothing was started for them.
     */
    notConnected: (product: string) =>
      `Your Slack account is not connected to ${product}, so nothing was started. Ask a workspace admin to connect your account.`,
    /**
     * The same, where people link their own Slack account: how to, with the
     * console's address when the app knows it.
     */
    notLinked: (product: string, link?: string) =>
      `Your Slack account is not linked to ${product}, so nothing was started. Link it in ${product} under ${link ? `<${link}|Connected accounts>` : "Settings, Connected accounts"}, then ask again.`,
    /** In a Slack channel bound to a project, to someone asking about another person's message. */
    notTheirsInBound:
      "This channel is a project's channel in Humagen, where a message is asked only as its writer's own. Ask in the thread in your own words.",
  },
  editor: {
    askSelection: "Ask About Selection",
    selectionTooLarge: "Select at most 16,000 characters to include in the conversation draft.",
    region: (path: string) => `Editor for ${path}`,
    edit: (path: string) => `Edit ${path}`,
    plainText: "Plain text",
    diffLanguage: "Diff",
    find: "Find",
    findLabel: "Find in file",
    findNext: "Find Next",
    closeFind: "Close find",
    wrap: "Wrap",
    save: "Save",
    saving: "Saving…",
    saveShortcut: "Save (Ctrl or Command + S)",
    noMatches: "No matches found.",
    matchSelected: "Match selected.",
    searchWrapped: "Search continued from the beginning.",
    editTooLarge: "The edit exceeds the file size or 20,000-line limit.",
    fileTooLarge: (kib: number) =>
      `This file exceeds the editor limit of ${kib} KiB or 20,000 lines. Download it to edit locally.`,
    position: (line: number, column: number) => `Ln ${line}, Col ${column}`,
    lines: (count: number) => `${count} lines`,
    bytes: (count: number) => `${count.toLocaleString()} bytes`,
    readOnly: "Read only",
    indent: "Indent",
    unindent: "Unindent",
    keyboardHelp: "Tab indents. Escape then Tab moves focus.",
    review: "Change review",
    fileCount: (count: number) => `${count} ${count === 1 ? "file" : "files"}`,
    additions: (count: number) => `${count} additions`,
    deletions: (count: number) => `${count} deletions`,
    noChanges: "No changes from the saved file.",
    openDiff: "Open a unified diff to review changes.",
    changedFiles: "Changed files",
    binary: "Binary content changed. Open the original files to inspect it.",
    diffFor: (path: string) => `Diff for ${path}`,
    oldLine: "Old line",
    newLine: "New line",
    change: "Change",
    code: "Code",
    reviewColumn: "Review",
    added: "Added",
    removed: "Removed",
    comment: (path: string, side: "old" | "new", line: number) =>
      `Comment on ${path}, ${side} line ${line}`,
    cancelComment: "Cancel review comment",
    commentHint: "Prepare this comment in the conversation. Review and send it there.",
    addToDraft: "Add To Draft",
    commentPrepared: "Review comment prepared in the conversation draft.",
    reviewTruncated:
      "Showing the first 4,000 review lines. Download the complete file to inspect the remaining changes.",
    patchTooLarge: "This patch exceeds the 2 MiB review limit.",
    patchTooManyLines: "This patch exceeds the 20,000-line review limit.",
    invalidPatch: "The patch has malformed or incomplete unified diff hunks.",
    binaryPatch: "Binary patches cannot be reviewed as text. Open the original files.",
    noUnifiedDiff:
      "No unified diff found. Open a .diff or .patch file with file headers and @@ hunks.",
    comparisonTooLarge: "This comparison exceeds the 2 MiB per-file review limit.",
    comparisonTooManyLines: "This comparison exceeds the 20,000-line per-file review limit.",
  },
};

export type Copy = typeof defaultCopy;
