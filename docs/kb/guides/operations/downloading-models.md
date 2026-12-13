---
title: Downloading models from the web UI and API
summary: Turn on -models-dir to fetch GGUF files from Hugging Face onto the server with progress, resume and checksum checks, and to list and delete the files there.
category: guides
tags: [download, huggingface, gguf, models-dir, web-ui, api, disk]
updated: 2026-12-12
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
to a model. A split GGUF is one entry and all its parts are fetched. Vision
projectors (`mmproj`) are listed apart from models.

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

## A download does not add a model

The file lands in the directory and nothing else changes. It is served once a
model in the config names it:

```yaml
models:
  qwen3-0.6b:
    cmd: llama-server --port ${PORT} -m /srv/models/Qwen3-0.6B-Q4_K_M.gguf
```

The Downloads page copies a file's full path, and shows which models use each
file by looking for that path in their `cmd`.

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
- **Anyone who can reach the API can download and delete.** `-models-dir`
  adds no permission of its own; protect the server with `apiKeys` or `auth`.
- **Only the models directory is touched.** Paths that leave it and hidden
  files are refused. Files in the Hugging Face cache (`~/.cache/huggingface`)
  are neither used nor listed.
