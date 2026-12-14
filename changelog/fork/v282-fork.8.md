## v282-fork.8 (Dec 14, 2026)

Install llama.cpp from the web UI, so a new server goes from nothing to chatting without a shell.

Built on upstream `main` at `ec7239b`, six commits after v282. A config written for upstream works unchanged. [FORK.md](https://github.com/jmclaren7/llama-swap/blob/main/FORK.md) lists everything the fork changes.

----

### Features

- **Engines page**: with `--engines-dir`, the web UI installs llama.cpp's stable release or its newest build, recommends the build for your GPU (CUDA, Vulkan, ROCm, Metal or CPU), updates it and goes back to the build before. Builds come only from the llama.cpp project, their checksums are checked, and nothing needs root. A model's `cmd` stays the same over updates. See [Installing llama.cpp from the web UI](https://github.com/jmclaren7/llama-swap/blob/main/docs/kb/guides/operations/installing-engines.md). [#51](https://github.com/jmclaren7/llama-swap/pull/51)
- **First model from an installed engine**: when you add a model on the Downloads page, installed builds are offered first. [#51](https://github.com/jmclaren7/llama-swap/pull/51)
- **Installer**: it turns on the Engines page. Run it again to update an earlier install; the service file it replaces is kept as `llama-swap.service.old`. The uninstaller asks before it deletes installed builds. [#51](https://github.com/jmclaren7/llama-swap/pull/51)

### Worth knowing

- A GPU build is used only if it finds a GPU. Without its driver it would start and run models on the CPU without saying so. The guide lists what each build needs; ROCm needs AMD's runtime on the library path.
- Tried on Linux with an AMD GPU: the Vulkan and CPU builds ran models, and a ROCm build without its runtime was refused. CUDA, Metal and Intel GPUs are not yet tried. Windows is not supported yet ([#50](https://github.com/jmclaren7/llama-swap/issues/50)).
- llama.cpp's Linux builds need `libgomp1` and `libssl3`, which most desktop systems have and minimal containers may not.
