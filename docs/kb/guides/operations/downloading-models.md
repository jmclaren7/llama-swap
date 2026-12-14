---
title: Downloading models from the web UI and API
summary: Turn on -models-dir to fetch GGUF files from Hugging Face with progress, resume and checksum checks, list and delete them, and add a downloaded file to the config as a model.
category: guides
tags: [download, huggingface, gguf, models-dir, edit-config, add-model, web-ui, api, disk, audiocpp]
updated: 2026-12-14
---

# Downloading models from the web UI and API

llama-swap normally never writes model files. Started with `-models-dir`, it
may download into that one directory, and delete from it:

```bash
llama-swap -config config.yaml -watch-config -models-dir /srv/models
```

The directory must exist and be writable by the account llama-swap runs as.

In the web UI, open **Downloads**. Type `owner/repo`, `owner/repo:Q4_K_M` or
paste a huggingface.co link, press **List files**, and press **Download** next
to a model. A split GGUF is one entry and all its parts are fetched.
Projectors (`mmproj`) are listed apart from models. A model takes images, or
audio, only with its projector, so download that too and choose it in the
model's **Projector** field (see `guides/configuration/editing-models`).

The API does the same:

```console
$ curl 'http://localhost:8080/api/downloads/repo?repo=unsloth/Qwen3-0.6B-GGUF:Q4_K_M'
{"repo":"unsloth/Qwen3-0.6B-GGUF","commit":"50968a4…","groups":[{"name":"Qwen3-0.6B-Q4_K_M.gguf", …

$ curl -X POST http://localhost:8080/api/downloads \
    -d '{"repo":"unsloth/Qwen3-0.6B-GGUF","files":["Qwen3-0.6B-Q4_K_M.gguf"]}'

$ curl http://localhost:8080/api/downloads          # jobs, files, free space
$ curl -X DELETE http://localhost:8080/api/downloads/jobs/1
$ curl -X DELETE http://localhost:8080/api/downloads/files/Qwen3-0.6B-Q4_K_M.gguf
```

`POST` also takes `revision` (a branch, tag or commit) and `subdir`, a folder
inside the models directory.

## Adding a downloaded file as a model

A download alone changes nothing in the config: the file is served once a
model names it in its `cmd`. With `-edit-config` as well, the Downloads page
shows **Add to config** next to each finished GGUF file that no model uses,
and **Add another config** next to one that a model already uses.

```bash
llama-swap -config config.yaml -watch-config -edit-config -models-dir /srv/models
```

The new model is a copy of one you already have. Pick it under **Copy
settings from**; the model whose file name starts most like the new one is
suggested, which finds another quant of the same model. Given this model:

```yaml
macros:
  models: /srv/models
models:
  "qwen3-q4":
    name: "Qwen3 (Q4)"
    aliases: [qwen]
    cmd: |
      llama-server --port ${PORT}
      -m ${models}/Qwen3-0.6B-Q4_K_M.gguf
      --ctx-size 32768
    ttl: 600
```

adding `Qwen3-0.6B-Q8_0.gguf` writes this directly below it, in the same file:

```yaml
  "qwen3-0.6b-q8_0":
    name: "Qwen3-0.6B-Q8_0"
    description: "Added from the web UI on 2026-12-13 with the settings of qwen3-q4."
    cmd: |
      llama-server --port ${PORT}
      -m ${models}/Qwen3-0.6B-Q8_0.gguf
      --ctx-size 32768
    ttl: 600
```

What happens in a copy:

- **Copied as written:** the `cmd` with its macros and arguments, and every
  other key, comments included.
- **Swapped:** the value of the cmd's `-m` or `--model` argument.
- **Not copied:** `aliases`, `name` and `description`. The page lets you set
  the ID, name and description; the rest of the config is left as it is.
- **Options:** the panel lists the options of the copied model's server from
  a fixed catalog, such as llama-server's context size, `--lazy-mode` and
  speculative decoding. One you change is set in the copied `cmd`. Adding the same file twice with different
  options gives it two configurations, for example an n-gram table on disk
  and in RAM. See `guides/configuration/editing-models`.
- **Image models:** a diffusion model file is added the same way, as a copy
  of an image model's block with its `--diffusion-model` swapped. The panel
  then shows that model's VAE and text encoder in place of a projector.
- **Audio models:** a file in audio.cpp's layout is marked **audio.cpp
  model** with its family. It is added as a copy of a model that runs
  `audiocpp_server` with that family, and only those are offered. The copy
  gets its own `--model-id`, because the server answers to no other name.
- **Projector:** the copied model's projector comes along, unless it
  cannot fit the new file. The panel lists the projector files in the models
  directory, so another one, or none, can be chosen.
- **`capacities`:** the copied numbers belong to another file. With one pool,
  the page suggests the copied value moved by the difference in file size (in
  MiB, rounded up to the next 100), and you can type another. The line is
  marked `not measured` in the config. Load the model once and compare what it
  takes with what is declared.

The page shows the exact text before you save, and the whole config is loaded
with it before anything is written. A model added this way can only run a
command the config already runs, with a different file from the models
directory, and with options from that catalog. Anything else is an edit to
the config file.

Over the API, `POST /api/config/models/draft` returns the same draft without
writing, and `POST /api/config/models` writes it:

```console
$ curl -X POST http://localhost:8080/api/config/models \
    -d '{"file":"Qwen3-0.6B-Q8_0.gguf","from":"qwen3-q4","id":"qwen3-q8"}'
```

Only `file` is required. `from`, `id`, `name`, `description` and `capacities`
(`{"pool": 1234}`) take the suggested values when left out. `ttl`,
`options` (`{"lazy-mode": "on"}`, keys from `GET /api/config/options`) and
`projector` (a projector file relative to the models directory, or `""` for
none) replace what the copied model has.

## How a download behaves

- **One at a time.** Others wait in a queue.
- **Pinned to a commit.** The repo is resolved to a commit when the download
  starts, so a push to the repo cannot mix two versions of a file.
- **Checked.** Bytes go to `<name>.part`. The file takes its real name only
  when its size and checksum match what Hugging Face published. A mismatch
  deletes the partial file and fails the download.
- **Resumed.** A dropped connection is retried from where it stopped. A
  cancelled download, or one cut off by a restart, keeps its `.part` file;
  downloading the same file again continues it.
- **Not remembered across restarts.** The list of downloads lives in memory.
  After a restart, start the download again to resume it.
- **Config reloads do not interrupt it.**

## The first model

There is nothing to copy in a new config, so the first model starts from a
`llama-server` found on the machine: one installed on the Engines page, beside
llama-swap, on the `PATH` of the account it runs as, or in the usual places
such as `/usr/local/bin`. **Start
from** lists what was found, also later, when you want a model without another
one's settings. The block looks like this, with the options you choose added:

```yaml
models:
  "qwen3-0.6b-q8_0":
    name: "Qwen3-0.6B-Q8_0"
    description: "Added from the web UI on 2026-12-14."
    cmd: |
      /usr/local/bin/llama-server --host 127.0.0.1 --port ${PORT}
      -m /srv/models/Qwen3-0.6B-Q8_0.gguf
```

You do not need a config file to begin with. When `-edit-config` is on and the
`-config` file does not exist, llama-swap creates an empty one; its directory
has to exist. Only the server's path and the model's file are filled in, so the
API still cannot run a command of the caller's choosing. Over the API, name a
path from the draft's `servers` in `server`, in place of `from`.

With capacity routing and one pool, the capacity is estimated from the file
size. The context takes more on top, so check it against what the model uses.

## What goes wrong

- **`403` or "Downloads are off":** llama-swap was started without
  `-models-dir`.
- **`403` naming the repo:** it is private or gated, or the name is wrong.
  Without a token Hugging Face does not say which. For a gated model, accept
  its terms on its Hugging Face page and give llama-swap a token: set
  `HF_TOKEN` in its environment, or run `hf auth login` as the account it
  runs as. `HF_ENDPOINT` points it at a mirror.
- **`409` "a different file named … is already there":** two repos use the
  same file name, common for `mmproj-F16.gguf`. Give one of them a folder.
- **`409` on delete:** a model's `cmd` names the file. Remove the model first,
  or pass `?force=true`.
- **`507`:** the disk does not have room for the download plus 1 GiB, counting
  what queued downloads still need.
- **A deleted file frees no space:** it was a symlink. llama-swap removes the
  link and leaves what it points at.
- **No "Add to config" button:** llama-swap runs without `-edit-config`, the
  file is unfinished or already used by a model, or it is a later part of a
  split GGUF or a vision projector.
- **"llama-server was not found on this machine":** there is no model to copy
  and no server to start a new one with. Install llama.cpp on the Engines page
  (see `guides/operations/installing-engines`), or put `llama-server` on the
  `PATH` of the account llama-swap runs as. A service often has a shorter
  `PATH` than your shell.
- **"No model in the configuration can be copied":** a model can be copied
  when it is written as a block of keys under its ID and its `cmd` has a `-m`
  or `--model` argument without quotes. Write the first model by hand. An
  audio.cpp file needs a model of its own family to copy, since no other
  server loads it.
- **"rename the file":** its name has a space or another character that is
  not safe inside a `cmd`.
- **Anyone who can reach the API can download and delete.** `-models-dir`
  adds no permission of its own; protect the server with `apiKeys` or `auth`.
- **Only the models directory is touched.** Paths that leave it and hidden
  files are refused. Files in the Hugging Face cache (`~/.cache/huggingface`)
  are neither used nor listed.
