---
title: Changing a model's settings from the web UI and API
summary: With -edit-config, change a model's name, ttl, capacity and llama-server options, give one file several configurations, and remove a model, without opening the config file.
category: guides
tags: [edit-config, web-ui, api, models, llama-server, variants, reload]
config_keys: [models.*.cmd, models.*.ttl, models.*.name, models.*.description, models.*.capacities]
updated: 2026-12-13
---

# Changing a model's settings from the web UI and API

Started with `-edit-config`, llama-swap may rewrite a model's block in the
config. It changes the block where it stands and leaves every comment and
every other model alone.

```bash
llama-swap -config config.yaml -watch-config -edit-config -models-dir /srv/models
```

In the web UI, open a model and go to **Settings**. The form shows the name,
description, the idle time before unloading (`ttl`), the capacity in each
pool, and the llama-server options. Each edit is checked on the server and
the block as it would be written is shown before **Save** does anything.

## What can be set

The name, description, `ttl` and existing `capacities` values, and the
llama-server arguments in a fixed catalog (`GET /api/config/options`): the
context size, slots, the KV cache type, GPU layers, speculative decoding,
`--lazy-mode`, thinking, sampling defaults and a few more.

The catalog is the whole of what the editor can put into a `cmd`. Arguments
that take a path, a URL, a host or a key are not in it, so the API cannot
make llama-swap read or write other files or open a model's server to the
network. Anything else is still an edit of the config file.

An argument that is already written in the model's `cmd` is changed where it
stands. One that is not, including one that only a macro supplies, is added
on a new last line, where it wins:

```yaml
models:
  qwen4-ssd:
    cmd: |
      ${server} ${mtp}
      -m ${models}/Qwen4-35B-A3B-UD-Q6_K-00001-of-00002.gguf
      --ctx-size 65536
      --lazy-mode on        # added by the editor
    ttl: 3600
    capacities:
      gtt: 31800   # set in the web UI on 2026-12-13, not measured
```

A capacity whose value changes gets a comment saying it was set by hand. A
value that stays keeps its line and comment as they were.

## Several configurations of one file

A model file can be in the config more than once. On the **Downloads** page
a file that a model already uses offers **Add another config**, and a
model's **Settings** tab offers **Add a variant**. Both copy an existing
model's block and apply the options chosen in the panel, for example the
same weights with the n-gram table on disk (`--lazy-mode on`) and in RAM
(`--lazy-mode off`). Each one is a model of its own, with its own ID and its
own capacity. See `guides/operations/downloading-models`.

## Removing a model

**Remove model** on the Settings tab takes the model's block out of the
config. The model file stays; delete it on the Downloads page.

## API

```bash
curl http://localhost:8080/api/config/options
curl http://localhost:8080/api/config/models/qwen4-ssd
curl -X PUT 'http://localhost:8080/api/config/models/qwen4-ssd?dry_run=true' \
  -d '{"ttl": 600, "capacities": {"gtt": 30000}, "options": {"ctx-size": "32768", "lazy-mode": ""}}'
curl -X DELETE http://localhost:8080/api/config/models/qwen4-ssd
```

A field that is left out stays as it is. An option set to `""` is taken out
of the `cmd`, which leaves it to llama-server's default. `?dry_run=true`
runs every check and writes nothing; the answer holds the block before and
after.

## What goes wrong

- **403: -edit-config is off.** Start llama-swap with the flag.
- **422: an option is still set after the edit.** A macro in the `cmd` sets
  the argument, so taking the model's own line out does not return it to the
  default. Give it a value instead, such as `spec-type: none`.
- **422: to add arguments, write the cmd as a block.** The `cmd` is on one
  line or in quotes. Write it as `cmd: |` with the arguments on the lines
  below.
- **422: not written as a block of keys.** Models written as flow mappings
  (`{cmd: ...}`) or with YAML anchors are not edited.
- **400 on remove: something else refers to the model.** A group, profile or
  hook names it. Remove that first.
- **A loaded model is stopped by a save.** The config is reloaded, and the
  model starts with the new settings on its next request.
- **The capacity is not updated for you.** A larger context or a table moved
  between disk and RAM changes what the model takes. Set the value, or
  measure it.
