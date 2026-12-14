---
title: Installing llama.cpp from the web UI and API
summary: Turn on -engines-dir to install llama.cpp builds for your GPU, update them, and go back to an earlier build, without root and without changing a model's cmd.
category: guides
tags: [engines, llama.cpp, llama-server, install, update, rollback, vulkan, cuda, rocm, metal, engines-dir, web-ui, api]
updated: 2026-12-14
---

# Installing llama.cpp from the web UI and API

llama-swap starts inference servers; it does not contain one. With
`-engines-dir` it can install llama.cpp, whose `llama-server` runs GGUF models:

```bash
mkdir -p /srv/engines
llama-swap -config config.yaml -edit-config -models-dir /srv/models -engines-dir /srv/engines
```

The directory must exist and be writable by the account llama-swap runs as.
Nothing here needs root.

In the web UI, open **Engines** and press **Install** next to the build marked
**Recommended**. That mark comes from the GPUs on the Hardware page.

| Build | For | Needs, besides the build |
| --- | --- | --- |
| CUDA 13, CUDA 12 | NVIDIA cards. 12 is for older cards and drivers | the NVIDIA driver |
| Vulkan | AMD and Intel GPUs, and NVIDIA too | the GPU's Vulkan driver |
| ROCm | AMD GPUs | AMD's ROCm runtime, on the library path |
| Metal | Macs with Apple silicon | nothing |
| CPU | any machine | nothing |

**Stable** is the build behind llama.cpp's latest version release. **Newest** is
its latest build; several come out each day. Take one for a model or a fix the
stable release does not have.

## What an install does

1. Downloads the archives from the llama.cpp project on GitHub. No other
   source can be named.
2. Checks each file against the checksum GitHub lists.
3. Runs `llama-server --list-devices`. A GPU build has to find a GPU, because
   without one it would start all the same and run models on the CPU.
4. Makes the build the current one. The one before it stays on disk.

When a step fails nothing is installed, and the build in use stays in use.

## Use it in a model

A model added on the Downloads page can start from an installed engine: choose
it under **Start from**. In a config written by hand, name the path shown on the
Engines page:

```yaml
models:
  qwen3:
    cmd: |
      /srv/engines/llama.cpp/vulkan/current/llama-server --port ${PORT}
      -m /srv/models/Qwen3-0.6B-Q8_0.gguf
```

`current` is a link to the build in use, so an update needs no change here. To
hold a model to one build, name it: `.../vulkan/b12977/llama-server`.

## Update, go back, remove

An update is another install. A loaded model keeps the build it started with
until it is unloaded. **Use this one** goes back to a build that is still on
disk. A build can be removed when it is not in use, or when it is the last one
and no model's `cmd` starts it.

## API

```bash
curl http://localhost:8080/api/engines            # installed builds, and the running install
curl http://localhost:8080/api/engines/releases   # what can be installed here
curl -X POST http://localhost:8080/api/engines -d '{"variant": "vulkan", "build": "b12977"}'
curl -X DELETE http://localhost:8080/api/engines/job                # cancel it
curl -X POST http://localhost:8080/api/engines/vulkan/b12977/use    # go back to a build
curl -X DELETE http://localhost:8080/api/engines/vulkan/b13269
```

## What goes wrong

- **"The build finds no GPU it can use."** The GPU's driver or runtime is
  missing, or the account may not use the GPU. On Linux it has to be in the
  groups `render` and `video`: `sudo usermod -aG render,video <account>`, then
  restart llama-swap.
- **ROCm is installed and still not found.** Its libraries are not where the
  system looks. Put their directory, such as `/opt/rocm/lib`, in a file under
  `/etc/ld.so.conf.d/` and run `sudo ldconfig`.
- **"Error while loading shared libraries."** A minimal Linux lacks libraries
  llama.cpp uses. On Ubuntu and Debian: `sudo apt install libgomp1 libssl3`.
- **"GitHub allows no more requests from this address for now."** GitHub limits
  requests without an account to 60 an hour for each address. Answers are kept
  for 15 minutes, so this takes other programs on your network too.
- **Windows and FreeBSD.** llama-swap cannot install llama.cpp there. Get it
  from <https://github.com/ggml-org/llama.cpp/releases> and put `llama-server`
  on the `PATH`.
- **A model fails after an update.** Go back to the build before on the Engines
  page, and unload the model so it starts again.
