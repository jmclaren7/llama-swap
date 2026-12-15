---
title: Installing inference servers from the web UI and API
summary: Turn on -engines-dir to install llama.cpp, stable-diffusion.cpp and audio.cpp builds for your GPU, update them, and go back to an earlier build, without root and without changing a model's cmd.
category: guides
tags: [engines, llama.cpp, llama-server, stable-diffusion.cpp, sd-server, audio.cpp, audiocpp_server, install, update, rollback, vulkan, cuda, rocm, metal, engines-dir, web-ui, api]
updated: 2026-12-14
---

# Installing inference servers from the web UI and API

llama-swap starts inference servers; it does not contain one. With
`-engines-dir` it can install three of them:

| Project | Runs | Its server |
| --- | --- | --- |
| llama.cpp | text models, and vision and embedding models with them | `llama-server` |
| stable-diffusion.cpp | image models: text to image and image editing | `sd-server` |
| audio.cpp | speech models: text to speech, transcription, voice chat | `audiocpp_server` |

```bash
mkdir -p /srv/engines
llama-swap -config config.yaml -edit-config -models-dir /srv/models -engines-dir /srv/engines
```

The directory must exist and be writable by the account llama-swap runs as.
Nothing here needs root.

In the web UI, open **Engines**. Each project has its own card: open **Get
...** and press **Install** next to the build marked **Recommended**. That mark
comes from the GPUs on the Hardware page.

| Build | For | Needs, besides the build |
| --- | --- | --- |
| CUDA 13, CUDA 12 | NVIDIA cards, llama.cpp only. 12 is for older cards and drivers | the NVIDIA driver |
| Vulkan | AMD and Intel GPUs, and NVIDIA too | the GPU's Vulkan driver |
| ROCm | AMD GPUs; llama.cpp and stable-diffusion.cpp | AMD's ROCm runtime, on the library path |
| Metal | Macs with Apple silicon | nothing |
| CPU | any machine | nothing |

Which builds there are:

- **llama.cpp**: **Stable** is the build behind its latest version release.
  **Newest** is its latest build; several come out each day. Take one for a
  model or a fix the stable release does not have. Linux on x86 and ARM, and
  Macs with Apple silicon.
- **stable-diffusion.cpp** has no version releases, so the build offered is
  its latest. Linux on x86, and Macs with Apple silicon. It publishes no CUDA
  build for Linux: use Vulkan on an NVIDIA card.
- **audio.cpp**: **Stable** is its latest version, such as v0.9.8. **Newest**
  is its latest release when that is a build for one model family, such as
  v0.9.8-mr3-acemusic. Linux on x86, and Macs. Its CUDA build for Linux is made
  for Colab and its ROCm builds are marked as tests, so they are not offered;
  Vulkan runs on NVIDIA and AMD cards.

## What an install does

1. Downloads the archives from the project's own releases on GitHub. No other
   source can be named.
2. Checks each file against the checksum GitHub lists.
3. Runs the server with `--list-devices`. A GPU build has to find a GPU,
   because without one it would start all the same and run models on the CPU.
4. Makes the build the current one. The one before it stays on disk.

When a step fails nothing is installed, and the build in use stays in use. Each
project installs on its own, so one can be updated while another installs.

## Use it in a model

A model added on the Downloads page can start from an installed llama.cpp:
choose it under **Start from**. In a config written by hand, name the path
shown on the Engines page:

```yaml
models:
  qwen3:
    cmd: |
      /srv/engines/llama.cpp/vulkan/current/llama-server --port ${PORT}
      -m /srv/models/Qwen3-0.6B-Q8_0.gguf

  kokoro:
    cmd: |
      /srv/engines/audio.cpp/vulkan/current/audiocpp_server --host 127.0.0.1 --port ${PORT}
      --no-ui --backend vulkan
      --task tts --family kokoro_tts --model-id kokoro-82m
      --model /srv/models/kokoro-82m-q8_0.gguf --voice-id af_heart
```

`current` is a link to the build in use, so an update needs no change here. To
hold a model to one build, name it: `.../vulkan/b12977/llama-server`. The
programs find their libraries beside them, wherever llama-swap starts them
from.

## Update, go back, remove

An update is another install. A loaded model keeps the build it started with
until it is unloaded. **Use this one** goes back to a build that is still on
disk. A build can be removed when it is not in use, or when it is the last one
and no model's `cmd` starts it.

## API

Each project has its own paths, named by `llama.cpp`, `stable-diffusion.cpp`
or `audio.cpp`:

```bash
curl http://localhost:8080/api/engines                       # every project: installed builds, running install
curl http://localhost:8080/api/engines/llama.cpp/releases    # what can be installed here
curl -X POST http://localhost:8080/api/engines/llama.cpp -d '{"variant": "vulkan", "build": "b12977"}'
curl -X DELETE http://localhost:8080/api/engines/llama.cpp/job              # cancel it
curl -X POST http://localhost:8080/api/engines/llama.cpp/vulkan/b12977/use  # go back to a build
curl -X DELETE http://localhost:8080/api/engines/llama.cpp/vulkan/b13269
curl -X POST http://localhost:8080/api/engines/audio.cpp -d '{"variant": "vulkan", "build": "v0.9.8"}'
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
- **Kokoro answers "Could not load eSpeak-ng".** audio.cpp's text to speech
  turns text into sounds with eSpeak-ng, which it does not bring. On Ubuntu and
  Debian: `sudo apt install libespeak-ng1 espeak-ng-data`.
- **"GitHub allows no more requests from this address for now."** GitHub limits
  requests without an account to 60 an hour for each address. Answers are kept
  for 15 minutes, so this takes other programs on your network too. The
  Engines page asks about stable-diffusion.cpp and audio.cpp only when their
  **Get** is opened.
- **Windows and FreeBSD.** llama-swap cannot install the servers there. Get
  them from the projects' releases and put them on the `PATH`.
- **A model fails after an update.** Go back to the build before on the Engines
  page, and unload the model so it starts again.
