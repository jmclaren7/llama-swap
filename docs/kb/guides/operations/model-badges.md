---
title: What the model badges mean and where they come from
summary: The web UI shows what a model is and how it runs before it is ever loaded, from its GGUF file and its cmd. Set store.path to keep what servers report across restarts.
category: guides
tags: [web-ui, capabilities, gguf, mtp, moe, ngram, store, image-generation, sd-server]
config_keys: [store.path, models.*.cmd, models.*.capabilities]
updated: 2026-12-13
---

# What the model badges mean and where they come from

The Models list, a model's page and the Downloads page show badges for what
a model can do and how it is run. They come from three places.

| Source | When it is known | Examples |
| --- | --- | --- |
| The GGUF file's metadata | always, the file is read once | parameters, quantization, MoE, MTP head, n-gram table, trained context |
| The model's `cmd` | always | backend (ROCm, CUDA, Vulkan), MTP on, n-gram table on SSD or in RAM, slots, KV cache type, context size, vision, embeddings |
| The running server | after the model was loaded once | tool calling, input and output modalities, the loaded context |

A badge with a dashed outline is something the file can do that the `cmd`
leaves unused, such as an MTP head with no `--spec-type draft-mtp`.

Two servers are read this way: llama-server on a GGUF file, and
stable-diffusion.cpp's sd-server (below). Other servers give the same flags
other meanings, so their models show what the server reports and nothing
else.

## Image models

A model whose `cmd` runs `sd-server` is an image model. Its badges come from
the `cmd` alone: the backend, the number of steps, and whether it frees its
memory when idle. The files of such a model say almost nothing about
themselves, so the diffusion model is recognised by the `--diffusion-model`
argument, and its VAE and text encoder are listed on the Details tab.

sd-server does not report what a model can do. Declare it in the config, or
the model gets no Image Gen badge and is left out of the Playground's image
tab:

```yaml
models:
  minimax-h3-image:
    cmd: |
      sd-server --listen-port ${PORT}
      --diffusion-model /models/minimax_h3_image_pruned-UD-Q4_K_XL.gguf
      --vae /models/minimax-h3-image/diffusion_pytorch_model.safetensors
      --llm /models/qwen3vl_32b_minimax_h3-Q4_K_M.gguf
      --cfg-scale 1.0 --steps 6 --sampling-method euler --sigmas minimax-h3-image
    checkEndpoint: /v1/models      # sd-server has no /health
    capabilities:
      in: [text, image]            # image: it also edits images
      out: [image]
```

## Keeping what servers report

What a server reports is kept in llama-swap's store. Without `store.path`
the store is in memory, and a restart forgets it until each model is loaded
again:

```yaml
store:
  path: /var/lib/llama-swap/llama-swap.sqlite
```

With a path, the activity history and the reported capabilities survive a
restart. An entry is dropped when the model's `cmd` changes, because another
command may report something else.

## What goes wrong

- **No file badges.** The `cmd` has no `-m` file llama-swap can read: the
  path is wrong, or the file is not a GGUF.
- **Tool calling shows only after a load.** It depends on the chat template
  as the server reads it, so it is never taken from the file.
- **The quantization is not the file name's.** A link named after the model
  ID has no quantization in its name. llama-swap follows the link to the
  file's own name, and falls back to the metadata's type.
