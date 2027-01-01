# About this fork

This is a personal fork of llama-swap that tracks upstream closely and adds a
small set of dashboard features for running a single home-lab instance: editing
model aliases from the web UI, a Network page showing which URLs (LAN and
Tailscale) clients can use to reach the server, a Downloads page that
fetches model files from Hugging Face and adds them to the config, a Settings
tab that changes a model's options and vision projector, badges that say
what a model is before it is loaded, and the same for image models served by
stable-diffusion.cpp. Everything else follows upstream; the fork is rebased onto upstream's `main` regularly, and each fork
change is kept as one commit on top of it.

- Upstream: https://github.com/mostlygeek/llama-swap
- Tracked branch: `main`
- Last rebase: 2027-01-01, onto upstream `3a2f487f` (`config: keep cached capabilities when ports shift (#1587)`), 50 commits after the base `main` had before, `ec7239b2`; upstream's newest release in it is `v287`
- Backup of the pre-rebase fork tip: branch `rebase-backup-2027-01-01` (`a2889b0f`)

## Active changes

### Edit model aliases from the API and web UI

Opt-in `-edit-config` flag that lets `GET`/`PUT /api/aliases/{model...}` and an
Aliases card on the model Details tab change a model's aliases in the config
file that defines it. Only the alias lines are spliced, so comments and
formatting survive; the edited config is loaded through the full pipeline
before it is written. Without the flag the server stays read-only.

Rationale: change aliases without a shell on the host.

Files: `internal/configedit/`, `internal/config/merge.go`,
`internal/server/aliases.go`, `internal/server/aliases_test.go`,
`internal/server/server.go`, `internal/server/route_table_test.go`,
`llama-swap.go`, `ui/src/lib/aliasApi.ts`, `ui/src/lib/aliasApi.test.ts`,
`ui/src/components/model/ModelAliasesCard.svelte`,
`ui/src/components/model/ModelDetailsTab.svelte`,
`docs/kb/guides/configuration/editing-aliases.md`.

### Network page: addresses and Tailscale status

`GET /api/network` and a Network page listing the base URLs the instance can
be reached on (Tailscale name/address, LAN, configured host, loopback) with copy
buttons, plus Tailscale status from `tailscale status --json` (no new Go
dependency).

Rationale: answer "what URL do I give a client" from the dashboard.

Files: `internal/netinfo/`, `internal/server/network.go`,
`internal/server/network_test.go`, `internal/server/server.go`,
`internal/server/route_table_test.go`, `llama-swap.go`, `ui/src/App.svelte`,
`ui/src/components/AppSidebar.svelte`, `ui/src/lib/networkApi.ts`,
`ui/src/lib/networkApi.test.ts`, `ui/src/routes/Network.svelte`.

### Download model files from Hugging Face

Opt-in `-models-dir <directory>` flag that lets `/api/downloads` and a
Downloads page list a Hugging Face repo's GGUF files, download them into that
directory (queue, progress, resume, checksum check against the listed commit),
list the files there with the models that use each one, and delete them.
Without the flag the feature is off.

Rationale: fetch a model without a shell on the host.

Files: `internal/modeldl/`, `internal/server/downloads.go`,
`internal/server/downloads_test.go`, `internal/server/server.go`,
`internal/server/route_table_test.go`, `llama-swap.go`, `ui/src/App.svelte`,
`ui/src/components/AppSidebar.svelte`, `ui/src/lib/downloadsApi.ts`,
`ui/src/lib/downloadsApi.test.ts`, `ui/src/routes/Downloads.svelte`,
`docs/kb/guides/operations/downloading-models.md`.

### Install inference servers from the web UI

Opt-in `-engines-dir <directory>` flag that lets `/api/engines/{project}/...`
and an Engines page install builds of llama.cpp, stable-diffusion.cpp and
audio.cpp into that directory, switch between them and delete them. The page
offers each project's stable and newest build, and recommends a variant from
the detected hardware. A build comes only from the project's own releases and
is checked against the sha256 GitHub lists. It is used only after it ran here
(`--list-devices`) and, for a GPU build, found a GPU. A link named `current`
points at the build in use, so a model's `cmd` stays the same over updates,
and the build before is kept. Installed llama.cpp builds are offered first
when a model is added.

Each project publishes differently, and `internal/engines/projects.go` says
how: tags (`b12977`, `master-1247-bb5af6a`, `v0.9.8`), archive names, zip or
tarball, whether the archive has a top directory, and what `--list-devices`
prints.

Rationale: a new install needs an inference server before anything works, and
getting one took a shell. It needs no root: GPU drivers and runtimes are named,
not installed.

Files: `internal/engines/`, `internal/modeldl/diskfree.go`,
`internal/server/engines.go`, `internal/server/engines_test.go`,
`internal/server/server.go`, `internal/server/route_table_test.go`,
`internal/server/crosssite_test.go`, `internal/server/newmodel.go`,
`internal/server/addmodel.go`, `llama-swap.go`, `ui/src/App.svelte`,
`ui/src/components/AppSidebar.svelte`, `ui/src/lib/enginesApi.ts`,
`ui/src/lib/enginesApi.test.ts`, `ui/src/routes/Engines.svelte`,
`ui/src/components/engines/EngineProjectCard.svelte`,
`scripts/install.sh`, `scripts/uninstall.sh`, `README.md`,
`docs/kb/guides/operations/installing-engines.md`,
`docs/kb/guides/operations/downloading-models.md`.

### Add a downloaded file to the config as a model

With both `-edit-config` and `-models-dir`, `POST /api/config/models` (and
`/draft`, which only previews) and an "Add to config" panel on the Downloads
page add a model for a downloaded GGUF. The new block is a copy of an existing
model's block, written directly below it, with the cmd's `-m` value swapped,
`aliases` dropped, `name`/`description` replaced and `capacities` set to an
estimate marked as not measured. No free-form cmd is accepted, so the API
cannot make llama-swap run a command the config does not already run.

Rationale: serve a downloaded model without a shell on the host.

Files: `internal/configedit/addmodel.go`, `internal/configedit/addmodel_test.go`,
`internal/configedit/configedit.go`, `internal/modeldl/hub.go`,
`internal/server/addmodel.go`, `internal/server/addmodel_test.go`,
`internal/server/downloads.go`, `internal/server/server.go`,
`internal/server/route_table_test.go`, `ui/src/lib/downloadsApi.ts`,
`ui/src/lib/downloadsApi.test.ts`, `ui/src/routes/Downloads.svelte`,
`ui/src/components/downloads/AddModelPanel.svelte`,
`docs/kb/guides/operations/downloading-models.md`,
`docs/kb/guides/configuration/editing-aliases.md`.

### Model badges from the GGUF file and the cmd

The model list, a model's page and the Downloads page show what a model is
and how it runs without loading it. `internal/gguf` reads a GGUF file's
metadata header; `internal/modelinfo` turns it and the model's `cmd` into
features (MoE, MTP head and MTP on, n-gram table and where `--lazy-mode`
keeps it, backend, slots, KV cache type), the capabilities the cmd turns on
(vision, embeddings, reranker) and the context size. `/api/events` carries
them as `info` on each model, `/api/downloads` as `info` on each file. The
UI merges them with what the running server reported. Context sizes that are
round in binary units are shown that way (65536 as 64K, not 66K).

Rationale: capabilities used to appear only after a model was loaded, and
were gone after a restart unless `store.path` was set.

Files: `internal/gguf/`, `internal/modelinfo/`, `internal/modeldl/hub.go`
(`Quant`), `internal/server/apigroup.go`, `internal/server/downloads.go`,
`internal/server/server.go`, `ui/src/lib/capabilities.ts`,
`ui/src/lib/modelClasses.ts`, `ui/src/lib/types.ts`,
`ui/src/components/model/ModelBadges.svelte`,
`ui/src/components/model/ModelDetailsTab.svelte`,
`ui/src/routes/ModelsDash.svelte`, `ui/src/routes/ModelDetail.svelte`,
`ui/src/routes/Downloads.svelte`, `docs/kb/guides/operations/model-badges.md`.

### Start without a config and add the first model

With `-edit-config`, a `-config` file that does not exist is created empty.
Adding a model used to need another one to copy. Now the add-model panel also
offers the `llama-server` programs found on the machine, and is ready to save
with one of them when there is nothing to copy. The new block comes from a
fixed template and goes through the same changes and checks as a copy. `POST
/api/config/models[/draft]` takes `server`, which has to be one of the paths
the draft lists in `servers`.

Rationale: somebody who just installed this should get to a running model
without writing YAML.

Files: `internal/engines/find.go`, `internal/engines/find_test.go`,
`internal/configedit/newmodel.go`, `internal/configedit/newmodel_test.go`,
`internal/configedit/addmodel.go`, `internal/server/newmodel.go`,
`internal/server/newmodel_test.go`, `internal/server/addmodel.go`,
`llama-swap.go`, `ui/src/lib/downloadsApi.ts`,
`ui/src/lib/downloadsApi.test.ts`,
`ui/src/components/downloads/AddModelPanel.svelte`,
`ui/src/routes/ModelsDash.svelte`,
`docs/kb/guides/operations/downloading-models.md`.

### A config reload keeps the models it does not change

A reload used to build a new server and stop every model with the old one.
Now the old local router offers the new one each process whose settings stay
the same (`router.Handover`), and the new router takes it over instead of
making a new process. Labels, aliases, capacities, filters and groups are read
from the new config and do not count; a field added to `ModelConfig` later
counts until it is put on that list. Each process has a context of its own
instead of the router's, so shutting down the old router leaves the ones it
handed on alone.

So that a kept model also keeps its `${PORT}`, the reload loads the config
with `config.LoadConfigSourcesKeepingPorts`: a model keeps the port it had,
and a new one gets one that is free. Otherwise adding a model would move every
model sorted after it. At startup the ports are upstream's. The other loaders
are unchanged and record no ports.

A dry run of `PUT` or `DELETE /api/config/models/{model...}` answers with
`stops`, the loaded models the save would stop, and the Settings tab shows it.

Rationale: with the config edited from the web UI, every save unloaded large
models that then took minutes to load again.

Files: `internal/router/handover.go`, `internal/router/handover_test.go`,
`internal/router/base.go`, `internal/router/group.go`,
`internal/router/capacity.go`, `internal/router/matrix.go`,
`internal/config/ports.go`, `internal/config/ports_test.go`,
`internal/config/config.go`, `internal/config/load.go`,
`internal/config/macros.go`, `internal/config/merge.go`,
`internal/server/reload.go`, `internal/server/reload_test.go`,
`internal/server/server.go`, `internal/server/editmodel.go`,
`internal/configedit/editmodel.go`, `llama-swap.go`,
`ui/src/lib/configApi.ts`, `ui/src/lib/configApi.test.ts`,
`ui/src/components/model/ModelSettingsTab.svelte`,
`ui/src/components/model/ModelAliasesCard.svelte`,
`docs/kb/guides/configuration/configuration-overview.md`,
`docs/kb/guides/configuration/macros.md`,
`docs/kb/guides/configuration/editing-models.md`,
`docs/kb/guides/configuration/editing-aliases.md`, `docs/config.example.yaml`.

### Hardware page: memory of AMD APUs

An AMD APU was reported with only the memory reserved for it at boot, as
dedicated memory: 2 GiB on a machine whose GPU can use 102. It is now shared
system memory, with the reserved part and what the driver may map added up and
the reserved part given as `reserved_bytes`. This is what the performance
monitor already counted. An NVIDIA card whose driver does not answer is
reported with unknown memory, not as sharing system memory. A candidate to send
upstream.

Files: `internal/hw/apu_linux.go`, `internal/hw/apu_linux_test.go`,
`internal/hw/types.go`, `internal/hw/detect.go`, `internal/hw/detect_linux.go`,
`internal/hw/README.md`, `ui/src/lib/types.ts`, `ui/src/routes/Hardware.svelte`.

### Change a model's settings, add variants and remove a model

With `-edit-config`, `GET`/`PUT`/`DELETE /api/config/models/{model...}` read,
rewrite and remove a model's block, and a Settings tab on the model page
drives them. `PUT` changes the name, description, `ttl`, `capacities` values
and llama-server options from a fixed catalog (`GET /api/config/options`,
`internal/modelinfo/options.go`); `?dry_run=true` previews. `POST
/api/config/models` takes the same `options` and `ttl`, and a file that is
already used can be added again, so one file can have several
configurations. Options are validated against the catalog and no free-form
cmd is accepted; path, URL, host and key arguments are not in the catalog.

Rationale: tune models and try features such as `--lazy-mode` from the UI.

Files: `internal/configedit/cmdedit.go`, `internal/configedit/editmodel.go`,
`internal/configedit/editmodel_test.go`, `internal/configedit/addmodel.go`,
`internal/modelinfo/options.go`, `internal/server/editmodel.go`,
`internal/server/editmodel_test.go`, `internal/server/addmodel.go`,
`internal/server/server.go`, `internal/server/route_table_test.go`,
`ui/src/lib/configApi.ts`, `ui/src/lib/configApi.test.ts`,
`ui/src/lib/downloadsApi.ts`, `ui/src/components/model/ModelOptionsForm.svelte`,
`ui/src/components/model/ModelSettingsTab.svelte`,
`ui/src/components/downloads/AddModelPanel.svelte`,
`ui/src/routes/ModelDetail.svelte`, `ui/src/routes/Downloads.svelte`,
`docs/kb/guides/configuration/editing-models.md`,
`docs/kb/guides/operations/downloading-models.md`.

### Pick a model's vision projector

A model takes images only when its `cmd` loads a projector (`--mmproj`), and
the settings editor leaves path arguments out, so there was no way to turn
image input on from the UI. `PUT /api/config/models/{model...}` and `POST
/api/config/models[/draft]` take `projector`: a file relative to the models
directory, or `""` for none. The server accepts only a finished GGUF there
whose metadata says it is a projector and whose projection width matches the
model's embedding width, and writes the path itself, with the model's own
directory macro. `GET` lists the choices and how each fits (same model name,
same width only, or not at all). The Settings tab and the add-model panel
have a Vision projector field, and the options catalog gains a Vision group
(`--mmproj-offload`, image token limits). A copied model keeps the copied
projector unless it cannot fit the new file.

Also here: an update that changes nothing now reports a setting a macro
supplies instead of answering "unchanged".

Rationale: a multimodal model answers "image input is not supported" until
its projector is in the `cmd`, and that took an edit of the config file.
Tested together with MTP (`--spec-type draft-mtp`) on llama.cpp b12977.

Files: `internal/modelinfo/file.go`, `internal/modelinfo/model.go`,
`internal/modelinfo/options.go`, `internal/modelinfo/modelinfo_test.go`,
`internal/configedit/cmdedit.go`, `internal/configedit/editmodel.go`,
`internal/configedit/addmodel.go`, `internal/configedit/editmodel_test.go`,
`internal/server/projector.go`, `internal/server/projector_test.go`,
`internal/server/editmodel.go`, `internal/server/addmodel.go`,
`ui/src/lib/configApi.ts`, `ui/src/lib/configApi.test.ts`,
`ui/src/lib/downloadsApi.ts`, `ui/src/lib/types.ts`,
`ui/src/components/model/ProjectorField.svelte`,
`ui/src/components/model/ModelSettingsTab.svelte`,
`ui/src/components/model/ModelDetailsTab.svelte`,
`ui/src/components/downloads/AddModelPanel.svelte`,
`ui/src/routes/Downloads.svelte`,
`docs/kb/guides/configuration/editing-models.md`,
`docs/kb/guides/operations/downloading-models.md`.

### Image models: badges, options and files for sd-server

llama-swap already proxies the image endpoints and has an image playground,
but the fork's model badges and Settings tab read only llama-server's
arguments, so a model served by stable-diffusion.cpp's `sd-server` showed
nothing and could not be tuned or copied. Now a `cmd` that runs `sd-server`
is described as an image model: its diffusion model, VAE and text encoder,
its backend and steps. The options catalog has a second set for `sd-server`
(keys start with `sd-`), each model takes only its own server's options,
and `components` on `PUT /api/config/models/{model...}` and `POST
/api/config/models[/draft]` set the VAE, text encoder and other component
files from the models directory, the way `projector` does. `--diffusion-model`
counts as the model file, so another quant can be added as a copy.

The files of such models carry almost no metadata (the text encoder GGUF
tested has none), so nothing is inferred from them beyond the architecture
names converters write into diffusion GGUFs, and the component lists are
not filtered by fit.

Rationale: run and tune image models (MiniMax H3 Image) from the same UI.

Files: `internal/modelinfo/file.go`, `internal/modelinfo/model.go`,
`internal/modelinfo/options.go`, `internal/modelinfo/modelinfo_test.go`,
`internal/configedit/cmdedit.go`, `internal/configedit/editmodel.go`,
`internal/configedit/addmodel.go`, `internal/configedit/editmodel_test.go`,
`internal/server/components.go`, `internal/server/components_test.go`,
`internal/server/editmodel.go`, `internal/server/addmodel.go`,
`ui/src/lib/configApi.ts`, `ui/src/lib/configApi.test.ts`,
`ui/src/lib/downloadsApi.ts`, `ui/src/lib/types.ts`,
`ui/src/lib/capabilities.ts`, `ui/src/lib/capabilities.test.ts`,
`ui/src/components/model/ComponentFields.svelte`,
`ui/src/components/model/ModelSettingsTab.svelte`,
`ui/src/components/model/ModelDetailsTab.svelte`,
`ui/src/components/downloads/AddModelPanel.svelte`,
`docs/kb/guides/configuration/editing-models.md`,
`docs/kb/guides/operations/model-badges.md`,
`docs/kb/guides/operations/downloading-models.md`.

### Audio models: badges and options for audiocpp_server

llama-swap already proxies the speech endpoints, but the fork read every
`cmd` with a `--model x.gguf` argument as llama-server's. A model served by
audio.cpp's `audiocpp_server` was therefore offered llama-server's options
and a projector, and saving one wrote an argument the server does not take.
Now such a `cmd` is described as an audio model: `--task` gives it the Speech
or Transcription capability, and its family, backend, default voice and
session mode are badges. The options catalog has a third set for
`audiocpp_server` (keys start with `audio-`), with a new option kind, text,
for the default voice and language, whose pattern keeps a value from
carrying another argument. A model takes only its own server's options, and
an audio model takes no projector.

`audiocpp_server` ignores arguments it does not know, so the catalog holds
only the ten that were seen to change what version 0.9.8 does. A GGUF in
audio.cpp's layout (`general.architecture` `audiocpp`) is a file kind of its
own with its family. Adding one copies only a model of the same family, and
the copy's `--model-id` becomes the new model's ID unless the copied model
has `useModelName`, because the server answers to no other name.
For the same reason a request through an alias is sent on with the `--model-id`
from the `cmd` when the config sets no `useModelName`
(`internal/server/audioname.go`, `internal/server/audioname_test.go`,
`internal/server/filters.go`).

A projector that declares only an audio encoder no longer gives its model
the Vision capability. The model shows an Audio input badge instead, and the
field is named Projector. A transcription model on `audiocpp_server` is
listed under Audio, not Chat.

Rationale: run and tune speech models (Kokoro, Parakeet) from the same UI
without the editor breaking them.

Files: `internal/gguf/gguf.go`, `internal/modelinfo/file.go`,
`internal/modelinfo/model.go`, `internal/modelinfo/options.go`,
`internal/modelinfo/modelinfo_test.go`, `internal/configedit/cmdedit.go`,
`internal/configedit/editmodel.go`, `internal/configedit/addmodel.go`,
`internal/configedit/editmodel_test.go`, `internal/server/editmodel.go`,
`internal/server/addmodel.go`, `internal/server/components.go`,
`internal/server/audiomodel_test.go`, `ui/src/lib/configApi.ts`,
`ui/src/lib/configApi.test.ts`, `ui/src/lib/downloadsApi.ts`,
`ui/src/lib/types.ts`, `ui/src/lib/capabilities.ts`,
`ui/src/lib/capabilities.test.ts`, `ui/src/lib/modelClasses.ts`,
`ui/src/lib/modelClasses.test.ts`,
`ui/src/components/model/ModelOptionsForm.svelte`,
`ui/src/components/model/ModelSettingsTab.svelte`,
`ui/src/components/model/ModelDetailsTab.svelte`,
`ui/src/components/model/ProjectorField.svelte`,
`ui/src/components/downloads/AddModelPanel.svelte`,
`ui/src/routes/Downloads.svelte`,
`docs/kb/guides/configuration/editing-models.md`,
`docs/kb/guides/operations/model-badges.md`,
`docs/kb/guides/operations/downloading-models.md`.

### Refuse cross-site requests that change something

Upstream answers any browser origin by default, and without an API key it
allows every request. That suits inference, but the fork's endpoints edit the
config and delete model files, so any web page open in a browser that could
reach the server was able to do that too. Operator routes that change something
now refuse a request a page on another origin started. Origins named in
`security.cors.allowedOrigins` are let through, and so is a page that sends an
accepted API key itself. The rule is
applied where routes are registered, so a new endpoint gets it without being
listed, and a test checks every one.

Rationale: the fork's write endpoints are safe to have on by default only with
this. Upstream's own endpoints (unload, pause) gain it too.

Files: `internal/server/crosssite.go`, `internal/server/crosssite_test.go`,
`internal/server/route_table.go`, `internal/server/server.go`,
`docs/kb/guides/api-integration/cors.md`.

### Small UI changes

- The Activity views' "Table" tab is named "Requests" and comes second,
  after Graphs (`ui/src/components/ActivityView.svelte`).
- The sidebar shows a model's aliases under its ID, with a switch on the
  Settings page (`ui/src/components/AppSidebar.svelte`,
  `ui/src/stores/modelDisplay.ts`, `ui/src/routes/Settings.svelte`).

### Installer and README

`scripts/install.sh` installs this fork's release instead of upstream's. It
checks the download against `checksums.txt`, can install a given version, makes
a models directory, turns on `--edit-config` and `--models-dir`, and keeps the
old service file when it replaces one. The config it writes has no models,
where upstream's has two that need Docker. `scripts/uninstall.sh` asks for the
config and the downloaded models separately, and keeps what it was not told to
delete. The README opens with what the fork adds and how to install it, and
says which of upstream's install methods do not contain it.

Files: `scripts/install.sh`, `scripts/uninstall.sh`, `README.md`,
`.github/ISSUE_TEMPLATE/bug-report.md`.

### Fork documentation

This file and the fork notice at the top of `README.md`.

`AGENTS.md` is the fork's own: work is tracked in this repository's issues, and
it says what a session leaves behind and what waits for the owner. Upstream's
technical rules are kept. On a rebase, keep the fork's version and carry over
new technical rules from upstream's.

## Adaptations made in the 2027-01-01 rebase

This continues the 2026-12-25 attempt below, which was not published to
`main`, over 9 more upstream commits. 28 of the 29 fork commits were kept and
one was dropped (see "Superseded changes"). What needed a hand:

- `internal/config/macros.go`: upstream now records each model's `cmd` and
  `proxy` before `${PORT}` is filled in (#1587), on the lines where the fork
  takes the port from its own allocator. Both are kept. A model the reload
  keeps has the same recorded text as before, so it still counts as unchanged.
- `internal/server/reload_test.go`: `server.New` lost a parameter in #1521, and
  the last attempt's tests still passed a value for it, which landed in the
  fork's router options and crashed. The test calls now match.

## Adaptations made in the 2026-12-25 rebase

This continues the 2026-12-18 attempt below, which was not published to
`main`. All 29 fork commits were kept. What needed a hand:

- Config reload (`llama-swap.go`, `internal/server/server.go`). Upstream
  replaced the shared pause state with locks kept in the store (#1521) and
  moved the preload out of `server.New` into `StartPreload`, which runs after
  the old server has stopped. `New` follows upstream and still takes the
  fork's router options, so a reload keeps the models it does not change.
- `internal/server/server.go`: `CreateAuthMiddleware` takes the UI sessions as
  well (#1506), on the line where the fork passes its cross-site guard. Both
  are kept.
- Route table, its test and the sidebar's icon import: both sides added
  entries; all are kept.

Upstream's new `async.wait` model setting counts as a change that restarts the
model on a reload, like any setting not listed in `processPart`. The
configuration overview guide says so.

Known gap: a background video or image job on a model that a reload keeps goes
on running, but llama-swap forgets it (#56).

## Adaptations made in the 2026-12-18 rebase

All 29 fork commits were kept. Three needed a hand:

- Upstream added grant hooks (#1492), which gave `CreateAuthMiddleware` a
  second argument on the line where the fork passes its cross-site guard to
  `newRouteTable` (`internal/server/server.go`). Both are kept. The guard still
  runs after auth and looks only at the `operator` grant and at whether the
  page sent a key itself, so a grant hook that hands out `operator` by source
  address does not open the fork's write routes to other sites.
- Upstream rewrote the commit rules and the auth rule in its `AGENTS.md`
  (#1502, #1497). The fork's `AGENTS.md` is kept, and its "Read first" table
  now sends pull request drafts to `docs/development/commit-rules.md` and grant
  checks (`authgrants.go`) to `docs/development/auth-system.md`.
- `docs/kb/guides/configuration/configuration-overview.md`: both sides changed
  the `updated` date; the fork's later date is kept.

Upstream's commit rules now end a message with an `ai: <model>` line. The
fork's commits have not followed that so far; whether to is the owner's call.

## Adaptations made in the 2026-12-12 rebase

- Upstream moved routes to a grant-based router (`rt.handleFunc(path, grant, h)`,
  #1420/#1429). The fork's `/api/aliases/{model...}` (GET, PUT) and
  `/api/network` routes were re-registered with `grant.Operator`, matching the
  other `/api/*` UI routes, and added to `TestServer_RouteAccess`.
- Upstream replaced browser Basic auth with an API-key session sign-in (#1429)
  and UI requests now go through `apiFetch` in `ui/src/lib/uiAuth.ts`.
  `aliasApi.ts` and `networkApi.ts` were switched from raw `fetch` to
  `apiFetch` so they carry the UI session header and trigger re-sign-in on 401/403.

## Superseded changes

- **Keep discovered capabilities when a model's port changes**
  (`internal/capcompat/service.go`), dropped on 2027-01-01. Upstream
  `3a2f487f` (#1587) does the same: `LocalKey` uses `ModelConfig.Hash`, which
  hashes `cmd` and `proxy` with `${PORT}` left in. The fork replaced the
  number after the fact; upstream's way also covers a port that is in the `cmd`
  but not in the `proxy`. Keys with a port in them change, so capabilities
  cached by an earlier build are found out again once.

Nothing else. Upstream added alias validation (#1425, #1447, #1454) but no way
to edit aliases, and no network/Tailscale address page.

## Undocumented changes

None found on 2026-12-18, 2026-12-25 or 2027-01-01: every file that differs from upstream is named in
this document. Before the 2026-12-12 rebase there was no FORK.md; intent was
reconstructed from the two fork commits of that time (`a5ccab2`, `8657cc3`).

## GitHub workflows

The Go tests (Linux and Windows), the UI tests, the config schema check and the
release build run here. These are upstream's and are switched off in this
repository's Actions settings, so their files stay unchanged:

| Workflow | Why it is off |
| --- | --- |
| `containers.yml`, `unified-docker*.yml` | build and publish upstream's images, daily |
| `publish-chart.yml` | publishes upstream's Helm chart on every tag |
| `closeinactive.yml` | closes quiet issues; here issues are the record of what is left to do |

The 2026-12-25 rebase brought no new workflow files. Upstream changed
`unified-docker.yml` and `unified-docker-backend.yml`, which are off here.

After a rebase, look for new workflows and switch off the ones that do not
belong: `gh workflow list --all`, `gh workflow disable <file>`.

`release.yml` skips the step that updates upstream's Homebrew tap. It is the
one workflow file the fork changes: it also reads the fork's notes from
`changelog/fork/`. `.goreleaser.yaml` has a fixed `project_name`, and `make
test-all` includes the `changelog` package.

## Releasing

Versions are `v<upstream version>-fork.<n>`, such as `v282-fork.6`.

1. Write `changelog/fork/<tag>.md` on `main`. Its first line is a heading, and
   the rest becomes the release notes. The build stops without it.
2. Push the tag. GitHub builds every platform and publishes the archives with
   their checksums.
3. Check that `scripts/install.sh` finds the release.
