---
title: Changing a model's settings from the web UI and API
summary: With -edit-config, change a model's name, ttl, capacity, server options, projector, image-model files and audio-model defaults, give one file several configurations, and remove a model.
category: guides
tags: [edit-config, web-ui, api, models, llama-server, sd-server, audiocpp, image-generation, speech, voice, variants, vision, mmproj, reload]
config_keys: [models.*.cmd, models.*.ttl, models.*.name, models.*.description, models.*.capacities, models.*.useModelName]
updated: 2026-12-14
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
pool, the projector, and the options of the model's server. Each edit is
checked on the server and the block as it would be written is shown before
**Save** does anything, with the loaded models the save would stop.

## What can be set

The name, description, `ttl` and existing `capacities` values, and the
llama-server arguments in a fixed catalog (`GET /api/config/options`): the
context size, slots, the KV cache type, GPU layers, speculative decoding,
`--lazy-mode`, thinking, sampling defaults and a few more.

The catalog is the whole of what the editor can put into a `cmd`. Arguments
that take a path, a URL, a host or a key are not in it, so the API cannot
make llama-swap read or write other files or open a model's server to the
network. The one file the editor sets is the vision projector, which is
picked from the models directory (see below). Anything else is still an edit
of the config file.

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

## Image input: the vision projector

A model takes images when llama-server loads its vision projector beside it
(`--mmproj`). The projector is a separate GGUF file. Looking up a repository
on the **Downloads** page lists it under **Projectors**; two repositories
often use the same file name, so give each a folder. A projector with an
audio encoder gives a model audio input the same way, and is marked **Audio
projector**.

Once the file is in the models directory, the **Projector** field lists it,
on a model's Settings tab and in the panel that adds a model. Each file is
marked by how it fits the model:

- **made for this model:** the projector names the same model and projects
  to the width of its embeddings.
- **another name:** the width matches, so llama-server loads it, but the two
  may not have been trained together. A fine-tune usually works with the
  projector of the model it was made from.
- **does not fit:** the widths differ and llama-server would refuse to
  start. It cannot be chosen.

```yaml
models:
  qwen4-vision:
    cmd: |
      ${server} ${mtp}
      -m ${models}/Qwen4-35B-A3B-UD-Q6_K-00001-of-00002.gguf
      --ctx-size 65536
      --mmproj ${models}/qwen4/mmproj-F16.gguf      # added by the editor
```

The projector is picked, not typed. A request names a file relative to the
models directory; the server checks that it is a finished projector file
that fits, and writes its path with the same directory macro as the model's
own file. A projector the `cmd` loads from somewhere else is shown and can
be kept or taken out.

The projector is loaded with the model and takes at least its own size in
memory, so add that to the model's capacity. The **Vision** group of the
options holds `--mmproj-offload` and the image token limits. A model added
as a copy keeps the copied model's projector, unless it cannot fit the new
file; the panel says when it was left out.

## Image models

A model whose `cmd` runs stable-diffusion.cpp's `sd-server` gets that
server's options in place of llama-server's: steps, size, CFG scale,
sampler, scheduler, sigma preset and seed, and how memory is used
(`--weight-residency-ttl`, `--offload-to-cpu`, `--max-vram`, VAE tiling).
Their keys start with `sd-`, as in `sd-steps`. The image settings are
defaults: a request that names its own size or steps gets those. An option
of the other server is refused.

An image model is several files. The Settings tab shows the VAE and the text
encoder, and any other component the `cmd` names, each with a list of the
GGUF and safetensors files in the models directory. The files say nothing
about what they are for, so the list is not filtered: take the ones the
model's page names. Over the API they are `components`, by role:

```bash
curl -X PUT http://localhost:8080/api/config/models/minimax-h3-image \
  -d '{"options": {"sd-steps": "8"}, "components": {"llm": "qwen3vl_4b.gguf", "vae": ""}}'
```

The roles are `vae`, `llm` (the text encoder), `llm_vision`, `connectors`,
`clip_l`, `clip_g` and `t5xxl`. `""` takes a file out of the `cmd`. As with
the projector, a file is named relative to the models directory and written
with the model's own directory macro.

Another quant of an image model is added like any other file: **Add to
config** on the Downloads page copies an image model's block and swaps its
`--diffusion-model`. The first image model has to be written by hand; see
`guides/operations/model-badges` for a working block.

## Audio models

A model whose `cmd` runs audio.cpp's `audiocpp_server` gets that server's
options: the default voice and language, the output gain and peak limiter,
the backend, the session mode, threads, and when the server frees the
model's memory. Their keys start with `audio-`. Such a model takes no
projector, and an option of another server is refused.

```bash
curl -X PUT http://localhost:8080/api/config/models/kokoro-82m \
  -d '{"options": {"audio-voice-id": "af_bella", "audio-output-gain-db": "3"}}'
```

The default voice is typed: one of the model's voice names, or a blend such
as `af_heart(1)+af_bella(0.5)`. The field offers the names in the model's
`capabilities.voices`. It takes letters, digits and `_ . - ( ) +`, nothing
that could start another argument.

`audiocpp_server` accepts any argument and ignores the ones it does not
know, so the catalog holds only arguments that were seen to change what the
server does. `--speaking-rate`, for one, does nothing there; a request sets
`speed` instead.

Another quant is added as a copy of a model of the same family: the
`audiocpp.model_spec.family` in the file has to be the copied `--family`.
`audiocpp_server` answers only to the ID its `cmd` gives the model, so the
copy's `--model-id` becomes the new model's ID. It stays as it is when the
copied model has `useModelName`, which sends one fixed name whatever was asked
for.

Aliases need nothing more: llama-swap sends the `--model-id` from the `cmd`,
whichever name a request used. Only when the `cmd` names a `--config` file,
which can hold several models, the name in the request goes through unchanged.

```yaml
models:
  kokoro-82m:
    cmd: |
      audiocpp_server --host 127.0.0.1 --port ${PORT} --no-ui --backend vulkan
      --task tts --family kokoro_tts --model-id kokoro-82m
      --model /models/kokoro-82m-q8_0.gguf
    aliases: [tts-1]
```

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
curl -X PUT http://localhost:8080/api/config/models/qwen4-ssd \
  -d '{"projector": "qwen4/mmproj-F16.gguf"}'
curl -X DELETE http://localhost:8080/api/config/models/qwen4-ssd
```

A field that is left out stays as it is. An option set to `""` is taken out
of the `cmd`, which leaves it to the server's default. `projector` names a
file relative to the models directory, and `""` takes the projector out.
`GET` answers with the projector the `cmd` loads and, under `projectors`,
the files that can be chosen and how each fits. `?dry_run=true`
runs every check and writes nothing; the answer holds the block before and
after, and under `stops` the loaded models that saving would stop (`null`
when llama-swap cannot tell).

## What goes wrong

- **403: -edit-config is off.** Start llama-swap with the flag.
- **422: an option is still set after the edit.** A macro in the `cmd` sets
  the argument, so taking the model's own line out does not return it to the
  default. Give it a value instead, such as `spec-type: none`.
- **Image requests fail with "image input is not supported".** The model's
  `cmd` loads no projector. Choose one in the Projector field.
- **400: the projector does not fit this model.** It projects to another
  width than the model's embeddings. Download the one from the model's own
  repository.
- **404: not a finished vision projector file in the models directory.**
  The name is not a file there, the download is unfinished, or the file is
  not a projector. Paths outside the directory are never accepted.
- **403 when choosing a projector.** llama-swap runs without `-models-dir`.
  Taking a projector out works without it.
- **400: an option of another server.** `ctx-size` on an image or audio
  model, or `sd-steps` on a llama-server model. Each model takes the options
  of the server its `cmd` runs.
- **"unknown model id" from an audio model.** Its `useModelName` is not the
  `--model-id` in its `cmd`, or the `cmd` has a `--config` file without a model
  of that name.
- **400: this file is an audio.cpp model.** It was added as a copy of a model
  that runs another server, or another family. Copy a model that runs
  `audiocpp_server` with the file's family; the first one is written by hand.
- **422: the cmd would still name the model.** A macro in the copied `cmd`
  sets `--model-id`, so the copy cannot get its own. Move it out of the
  macro, or set `useModelName`.
- **404: not a finished GGUF or safetensors file in the models directory.**
  A component names a file that is not there, is still downloading, or is a
  vision projector.
- **422: to add arguments, write the cmd as a block.** The `cmd` is on one
  line or in quotes. Write it as `cmd: |` with the arguments on the lines
  below.
- **422: not written as a block of keys.** Models written as flow mappings
  (`{cmd: ...}`) or with YAML anchors are not edited.
- **400 on remove: something else refers to the model.** A group, profile or
  hook names it. Remove that first.
- **A loaded model is stopped by a save that changes how it starts:** its
  options, projector, files or `ttl`. It starts with the new settings on its
  next request. A new name, description or capacity leaves it running, and
  so do other models. See `guides/configuration/configuration-overview`.
- **The capacity is not updated for you.** A larger context or a table moved
  between disk and RAM changes what the model takes. Set the value, or
  measure it.
