package engines

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Project is an inference server whose builds llama-swap installs from the
// project's own GitHub releases. Each publishes them its own way: the tags,
// the archive names and formats, and what its server prints about the GPUs
// it found all differ, so each project says how to read them.
type Project struct {
	// Key names the project in the API, and is its directory under the
	// engines directory.
	Key string
	// For says which models it runs: text, images or speech.
	For string
	// Repo is the GitHub repository builds come from.
	Repo string
	// Server is the program a model's cmd starts.
	Server string
	// Platforms are the systems it publishes builds for.
	Platforms []string

	build        *regexp.Regexp
	buildExample string
	// strip leaves out the directory everything in an archive is in.
	strip    bool
	variants func(release Release, goos, goarch string) []Variant
	stable   func(ctx context.Context, r *Releases) (Release, error)
	newest   func(ctx context.Context, r *Releases) (Release, error)
	// devices reads what Server --list-devices prints and returns the GPUs.
	devices func(output string) []string
}

// LlamaCpp runs text models, and embeddings and vision through them.
var LlamaCpp = &Project{
	Key: "llama.cpp", For: "text", Repo: "ggml-org/llama.cpp", Server: "llama-server",
	Platforms:    []string{"linux/amd64", "linux/arm64", "darwin/arm64"},
	build:        regexp.MustCompile(`^b[0-9]{1,9}$`),
	buildExample: "b12977",
	strip:        true,
}

// StableDiffusionCpp runs image models. It tags every build it publishes as
// master-<count>-<commit> and has no version releases, so the latest build
// is the one to take.
var StableDiffusionCpp = &Project{
	Key: "stable-diffusion.cpp", For: "images", Repo: "leejet/stable-diffusion.cpp", Server: "sd-server",
	Platforms:    []string{"linux/amd64", "darwin/arm64"},
	build:        regexp.MustCompile(`^master-[0-9]{1,9}-[0-9a-f]{7,40}$`),
	buildExample: "master-1247-bb5af6a",
}

// AudioCpp runs speech models: text to speech, transcription and speech to
// speech. Its version releases are v0.9.8 and so on; a tag with more after
// the version is a build for one model family, so it is offered as the
// newest but not as the stable one.
var AudioCpp = &Project{
	Key: "audio.cpp", For: "speech", Repo: "0xShug0/audio.cpp", Server: "audiocpp_server",
	Platforms:    []string{"linux/amd64", "darwin/amd64", "darwin/arm64"},
	build:        regexp.MustCompile(`^v[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}(-[a-z0-9]{1,24}){0,4}$`),
	buildExample: "v0.9.8",
}

// Projects are the ones llama-swap can install, in the order they are shown.
var Projects = []*Project{LlamaCpp, StableDiffusionCpp, AudioCpp}

// The functions refer to the projects, so they are set here rather than
// above, where Go would see a cycle.
func init() {
	LlamaCpp.variants, LlamaCpp.stable, LlamaCpp.newest, LlamaCpp.devices = llamaVariants, llamaStable, llamaNewest, llamaDevices
	StableDiffusionCpp.variants, StableDiffusionCpp.stable, StableDiffusionCpp.newest, StableDiffusionCpp.devices = sdVariants, latestWithVariants, latestWithVariants, sdDevices
	AudioCpp.variants, AudioCpp.stable, AudioCpp.newest, AudioCpp.devices = audioVariants, audioStable, latestWithVariants, audioDevices
}

// ProjectNamed returns the project with the given key.
func ProjectNamed(key string) (*Project, bool) {
	i := slices.IndexFunc(Projects, func(p *Project) bool { return p.Key == key })
	if i < 0 {
		return nil, false
	}
	return Projects[i], true
}

// Supports reports whether the project publishes builds for a system.
func (p *Project) Supports(goos, goarch string) bool {
	return slices.Contains(p.Platforms, goos+"/"+goarch)
}

// published reports whether a release has its files for the systems the
// project builds for. A release is listed before they are all there.
func (p *Project) published(release Release) bool {
	for _, platform := range p.Platforms {
		goos, goarch, _ := strings.Cut(platform, "/")
		if len(p.variants(release, goos, goarch)) == 0 {
			return false
		}
	}
	return true
}

// latestWithVariants is the newest release with programs in it.
func latestWithVariants(ctx context.Context, r *Releases) (Release, error) {
	var list []githubRelease
	if err := r.read(ctx, "/releases?per_page=20", &list); err != nil {
		return Release{}, err
	}
	for _, g := range list {
		if !g.Draft && r.project().build.MatchString(g.Tag) && r.project().published(g.release()) {
			return g.release(), nil
		}
	}
	return Release{}, fmt.Errorf("%w: none of the latest releases of %s has programs", ErrUpstream, r.project().Key)
}

var audioVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

func audioStable(ctx context.Context, r *Releases) (Release, error) {
	var list []githubRelease
	if err := r.read(ctx, "/releases?per_page=20", &list); err != nil {
		return Release{}, err
	}
	for _, g := range list {
		if !g.Draft && !g.Prerelease && audioVersion.MatchString(g.Tag) && r.project().published(g.release()) {
			release := g.release()
			release.Version = g.Tag
			return release, nil
		}
	}
	return Release{}, fmt.Errorf("%w: none of the latest releases of audio.cpp is a version with programs", ErrUpstream)
}

// sdAsset matches stable-diffusion.cpp's archives:
//
//	sd-master-bb5af6a-bin-Linux-Ubuntu-24.04-x86_64-vulkan.zip
//	sd-master-bb5af6a-bin-Linux-Ubuntu-24.04-x86_64.zip (CPU)
//	sd-master-bb5af6a-bin-Darwin-macOS-26.7.3-arm64.zip (Metal)
var sdAsset = regexp.MustCompile(`^sd-.+-bin-(Linux-Ubuntu|Darwin-macOS)-[0-9.]+-(x86_64|arm64)(?:-(vulkan|rocm-[0-9.]+))?\.zip$`)

func sdVariants(release Release, goos, goarch string) []Variant {
	system := map[string]string{"linux": "Linux-Ubuntu", "darwin": "Darwin-macOS"}[goos]
	arch := map[string]string{"amd64": "x86_64", "arm64": "arm64"}[goarch]
	var out []Variant
	for _, a := range release.Assets {
		m := sdAsset.FindStringSubmatch(a.Name)
		if m == nil || m[1] != system || m[2] != arch || a.SHA256 == "" {
			continue
		}
		key := "cpu"
		switch {
		case strings.HasPrefix(m[3], "rocm"):
			key = "rocm"
		case m[3] != "":
			key = m[3]
		case goos == "darwin":
			key = "metal"
		}
		out = append(out, Variant{Key: key, Assets: []Asset{a}})
	}
	return sortVariants(out)
}

// audioAsset matches audio.cpp's archives of programs:
//
//	audio-v0.9.8-bin-ubuntu-x64-vulkan.tar.gz
//	audio-v0.9.8-bin-macos-arm64-metal.tar.gz
//
// Its CUDA build for Linux is made for Colab and its ROCm builds are marked
// as tests, so only these are offered. Vulkan runs on NVIDIA cards too.
var audioAsset = regexp.MustCompile(`^audio-.+-bin-(ubuntu|macos)-(x64|arm64)-(cpu|vulkan|metal)\.tar\.gz$`)

func audioVariants(release Release, goos, goarch string) []Variant {
	system := map[string]string{"linux": "ubuntu", "darwin": "macos"}[goos]
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[goarch]
	var out []Variant
	for _, a := range release.Assets {
		m := audioAsset.FindStringSubmatch(a.Name)
		// A release may also hold the archives of a build for one model
		// family, named after a longer tag.
		if m == nil || m[1] != system || m[2] != arch || a.SHA256 == "" || !strings.HasPrefix(a.Name, "audio-"+release.Build+"-bin-") {
			continue
		}
		out = append(out, Variant{Key: m[3], Assets: []Asset{a}})
	}
	return sortVariants(out)
}

// sdDevices reads sd-server --list-devices, which prints a line of name and
// description, separated by a tab, for each device:
//
//	Vulkan0	AMD Radeon 8060S Graphics (RADV STRIX_HALO)
//	CPU	AMD RYZEN AI MAX+ 395 w/ Radeon 8060S
func sdDevices(output string) []string {
	devices := []string{}
	for _, line := range strings.Split(output, "\n") {
		name, description, found := strings.Cut(strings.TrimRight(line, "\r"), "\t")
		if !found || strings.HasPrefix(name, "CPU") || strings.ContainsAny(name, " :") {
			continue
		}
		devices = append(devices, strings.TrimSpace(description))
	}
	return devices
}

// audioDevice is a line of audiocpp_server --list-devices:
//
//	Vulkan:0 "AMD Radeon 8060S Graphics (RADV STRIX_HALO)" [IGPU]
//	CPU:0 "AMD RYZEN AI MAX+ 395 w/ Radeon 8060S" [CPU]
var audioDevice = regexp.MustCompile(`(?m)^\w+:[0-9]+ "(.*)" \[(\w+)\]\s*$`)

func audioDevices(output string) []string {
	devices := []string{}
	for _, m := range audioDevice.FindAllStringSubmatch(output, -1) {
		if m[2] != "CPU" {
			devices = append(devices, m[1])
		}
	}
	return devices
}
