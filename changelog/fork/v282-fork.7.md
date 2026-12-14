## v282-fork.7 (Dec 14, 2026)

Security fix for every earlier release of this fork, and a first run that needs no hand-written config.

**Please update if you run an earlier release with `--edit-config` or `--models-dir`.** A page on another web site, opened in a browser that can reach your server, could change the configuration or delete model files when no API key was set. Servers with an API key were not open to this.

Built on upstream `main` at `ec7239b`, six commits after v282. A config written for upstream works unchanged. [FORK.md](https://github.com/jmclaren7/llama-swap/blob/main/FORK.md) lists everything the fork changes.

----

### Security

- **Cross-site requests are refused**: requests that change something have to come from the web UI, a script, an origin in `security.cors.allowedOrigins`, or a page that sends an API key. Inference from browser apps on other origins works as before. [#34](https://github.com/jmclaren7/llama-swap/pull/34)

### Features

- **No config needed to start**: with `--edit-config`, a config file that does not exist is created empty. [#39](https://github.com/jmclaren7/llama-swap/pull/39)
- **Add a first model from the web UI**: a downloaded model can start from a `llama-server` found on the machine, where before it had to be a copy of another model. [#39](https://github.com/jmclaren7/llama-swap/pull/39)
- **Installer for this fork**: `scripts/install.sh` installs this fork's release on Linux, checks its checksum, and no longer writes example models that need Docker. [#37](https://github.com/jmclaren7/llama-swap/pull/37) [#41](https://github.com/jmclaren7/llama-swap/pull/41)
- **Builds for more platforms**: Linux and macOS on amd64 and arm64, Windows and FreeBSD on amd64. Earlier releases were for Linux amd64 only. The new ones are built and not yet tried on those systems. [#38](https://github.com/jmclaren7/llama-swap/pull/38)

### Fixes

- **Aliases of audio.cpp models**: a request through an alias was refused with "unknown model id" unless the config set `useModelName`. [#45](https://github.com/jmclaren7/llama-swap/pull/45)
- **Memory of AMD APUs**: the Hardware page showed only the part reserved at boot, such as 2 GiB where the GPU can use 102. [#42](https://github.com/jmclaren7/llama-swap/pull/42)
- **Finished downloads**: a download could show as done while its file was missing from the list for some seconds. [#44](https://github.com/jmclaren7/llama-swap/pull/44)
- **Uninstaller**: it asks about the config and the downloaded models separately, and keeps what you do not choose to delete. [#37](https://github.com/jmclaren7/llama-swap/pull/37)

### Worth knowing

- Behind a reverse proxy over plain http that replaces the `Host` header, as nginx does by default, the web UI's buttons answer with a 403. Pass the header on, or list the address you open in `security.cors.allowedOrigins`. See the [CORS guide](https://github.com/jmclaren7/llama-swap/blob/main/docs/kb/guides/api-integration/cors.md).
- Opening `/unload` by typing it in the address bar over plain http is refused. Use **Unload All** on the Models page.
