---
title: Editing aliases from the web UI and API
summary: Turn on -edit-config to add, remove and move model aliases without opening the config file, and know what a save does to running models.
category: guides
tags: [aliases, edit-config, web-ui, api, reload]
config_keys: [models.*.aliases]
updated: 2026-12-14
---

# Editing aliases from the web UI and API

llama-swap reads its config and normally never writes it. Started with
`-edit-config`, it may change the `aliases` list of a model. Together with
`-models-dir` it may also add a model for a downloaded file, as a copy of an
existing model's block (see `guides/operations/downloading-models`). It may
also change a model's settings and remove a model (see
`guides/configuration/editing-models`).

```bash
llama-swap -config config.yaml -watch-config -edit-config
```

In the web UI, open a model and go to **Details**. The Aliases card lists the
aliases, removes one with its ×, and adds one from the text box. Nothing is
written until you press **Save**.

The API does the same:

```console
$ curl http://localhost:8080/api/aliases/my-model
{"model":"my-model","aliases":["fast"],"source":"config.yaml","editable":true}

$ curl -X PUT http://localhost:8080/api/aliases/my-model \
    -d '{"aliases":["fast","gpt-4o-mini"]}'
```

`PUT` takes the complete list. Send `{"aliases":[]}` to remove them all. An
alias that another model holds is refused with `409`; add `"move": true` to
take it from that model in the same write.

## What a save does

- **It reloads the configuration, and loaded models keep running.** Aliases
  are not part of how a model is started. This is the same reload a hand edit
  triggers.
- Only the lines of the alias list change. Comments, blank lines and the rest
  of the file stay as written.
- The edited config is loaded in full before it is written. A change that
  would not load is refused and the file is left alone.
- With `-config-dir`, the edit goes to whichever file defines the model.
- Without `-watch-config`, llama-swap reloads by itself after the write.

## What goes wrong

- **`403` or a read-only card:** llama-swap was started without
  `-edit-config`.
- **`409`:** the alias belongs to another model, equals a model ID, or is a
  `filters.setParamsByID` key. Only the first can be moved.
- **`400`:** an alias may hold letters, digits and `. _ : / @ + -`, and must
  start with a letter or digit. Aliases already in the file are kept whatever
  they contain.
- **`422`:** the file is valid but written in a way the editor does not
  touch: a model as a `{flow: mapping}`, a `[list]` spread over several lines,
  or `${env.VAR}` in a place where the file is not plain YAML before
  substitution. Edit it by hand. The same status is returned when the config
  on disk does not load at all; fix that first.
- **Aliases shown greyed out** come from `filters.setParamsByID`, not from
  `aliases`. Change them in the filter.
- **Anyone who can reach the API can edit.** `-edit-config` adds no
  permission of its own; protect the server with `apiKeys` or `auth` as you
  would for `/api/models/unload`.
- **The config file must be writable** by the account llama-swap runs as. A
  read-only mount (a Kubernetes ConfigMap) fails with `500`.
