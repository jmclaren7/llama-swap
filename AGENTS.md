# Working on this fork

This is a fork of [mostlygeek/llama-swap](https://github.com/mostlygeek/llama-swap)
that is growing into one program for running a home AI server: models, the
inference servers that run them, and the machine's own setup. `FORK.md` lists
every change it makes to upstream.

## Issues are the memory

The owner walks away from sessions. Anything that lives only in a
conversation is a loose end, so the state of all work is in this repository's
[issues](https://github.com/jmclaren7/llama-swap/issues), where the next
session or a person can pick it up cold.

Starting:

1. List the open issues, `needs-decision` and `in-progress` first. Finish or
   hand back what is in progress before opening something new. Otherwise take
   the next issue of the lowest-numbered milestone.
2. Every piece of work has an issue before its first commit. Add the
   `in-progress` label and comment with the branch name.

While working:

3. A bug, gap or idea outside the current issue becomes its own issue when it
   is found.
4. A question for the owner goes into the issue as a comment, with the choices
   and a recommendation, plus the `needs-decision` label. Ask it in the
   conversation too, then carry on with work that does not depend on the
   answer. When the answer comes, write it in the issue and take the label off.

5. A review bot comments on each pull request within a few minutes. Read its
   findings (`gh api repos/{owner}/{repo}/pulls/<n>/comments`), fix or answer
   each one, and put fixes in a new commit. An open finding is a loose end.

Stopping, for any reason, including to wait for an answer:

6. Commit and push everything to its branch, and open a pull request, as a
   draft when it is unfinished. The body links its issue (`fix: #12`, or
   `update: #12` when the issue stays open).
7. Comment on each issue touched: what is done, what was tested and how, what
   is left, and what it waits for.

The session is done when `git status` is clean, every branch with work on it
has a pull request with no open findings, and someone reading only the issues could continue.

## What waits for the owner

Branches, commits, pushes to branches, pull requests and issues need no
permission. These wait for the owner's yes, each time:

- merging into `main`, rebasing it, or deleting branches
- publishing a release
- installing on a live server, or changing its config or models
- anything outside this repository, upstream's included

When merges are waiting, branch the next piece from `main` if it stands alone,
or from the branch it needs, and name that branch in the pull request.

## This repository is public

Issues, commits and pull requests are read by strangers. Describe machines by
type ("an AMD APU with 128 GB"). Names, addresses, hostnames and config from
the owner's machines go in their private server repository, and so do issues
about one particular machine. Describe a security problem by the behaviour
wanted, and publish the details with the fix.

## Keeping the rebase cheap

The fork is rebased onto upstream regularly, one commit per change.

- Put new behaviour in new files. Keep edits to upstream's files small.
- Give each change a section in `FORK.md`: what, why, files.
- Keep the Go module path and the existing config keys. A config for upstream
  has to work here unchanged.
- The config-editing API takes no free-form command or path. Options come from
  the catalog in `internal/modelinfo/options.go`, and files are picked by name
  from the models directory. Anything wider needs a decision.

## Code

- Go for the server, Svelte and TypeScript for the UI.
- Comments earn their place by saying why. Leave out ones that restate code.
- Name tests `TestServer_<name>`, `TestProxy_<name>` and so on.
- Run `make test-all` before a commit, and `make test-ui` too for a UI change.

Read first:

| Before | Read |
| --- | --- |
| testing a change | `docs/development/testing.md` |
| making a commit or drafting a pull request | `docs/development/commit-rules.md` |
| adding or changing support for an inference server | `docs/development/upstream-compat.md` |
| changing auth, who may call a route, or a grant check (`authgrants.go`) | `docs/development/auth-system.md` |
| changing a monitor in `internal/perf/monitor` | `docs/development/performance-monitor.md` |
| working on a program under `cmd/` | `cmd/AGENTS.md` |
| starting a dev server the owner asked for | `docs/development/dev-server.md` |
| opening a pull request upstream | `CONTRIBUTING.md` |

## Documentation

- A config option that is added, removed or changes meaning needs a guide
  under `docs/kb/guides/`, besides `docs/config.example.yaml` and
  `docs/config-schema.json`. Extend the guide that covers the topic before
  adding one. `docs/kb/README.md` has the format, and `make test-dev` checks it.
- `docs/docs-agent-prompt.md` is generated from
  `ui/src/lib/prompts/docsAgent.ts`. Run `go generate ./docs` after changing
  the original.
- `docs/config-schema.json` is the only copy of the schema. If it moves, update
  the `$schema` URLs in `docs/config.example.yaml` and the guides.
