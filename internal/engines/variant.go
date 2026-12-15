package engines

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/mostlygeek/llama-swap/internal/hw"
)

// Variant is a build for one kind of hardware.
type Variant struct {
	// Key names the variant, also in the path of an installed build, so it
	// leaves out versions that change: cuda13, not cuda-13.5.
	Key string
	// Assets are the archives to unpack together, the programs first.
	Assets []Asset
}

// Size is how much there is to download.
func (v Variant) Size() int64 {
	var n int64
	for _, a := range v.Assets {
		n += a.Size
	}
	return n
}

// order is how variants are listed, and which of several installed ones a
// new model starts with.
var order = []string{"cuda13", "cuda12", "metal", "vulkan", "rocm", "cpu"}

var labels = map[string]string{
	"cuda13": "CUDA 13", "cuda12": "CUDA 12", "metal": "Metal", "vulkan": "Vulkan", "rocm": "ROCm", "cpu": "CPU",
}

// Label is the variant's name for people.
func Label(key string) string {
	if label, ok := labels[key]; ok {
		return label
	}
	return key
}

func rank(key string) int {
	if i := slices.Index(order, key); i >= 0 {
		return i
	}
	return len(order)
}

var assetPattern = regexp.MustCompile(`^llama-b[0-9]+-bin-(ubuntu|macos)-(?:(vulkan|rocm-[0-9.]+|cuda-([0-9]+)[0-9.]*)-)?(x64|arm64)\.tar\.gz$`)

// llamaVariants returns what a llama.cpp release has for a platform, in
// display order. An asset without a checksum is left out: there would be
// nothing to check the download against. The other projects' are in
// projects.go.
func llamaVariants(release Release, goos, goarch string) []Variant {
	system := map[string]string{"linux": "ubuntu", "darwin": "macos"}[goos]
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[goarch]
	var out []Variant
	for _, a := range release.Assets {
		m := assetPattern.FindStringSubmatch(a.Name)
		if m == nil || m[1] != system || m[4] != arch || a.SHA256 == "" {
			continue
		}
		v := Variant{Assets: []Asset{a}}
		switch {
		case m[3] != "":
			v.Key = "cuda" + m[3]
			// The CUDA libraries are an archive of their own.
			i := slices.IndexFunc(release.Assets, func(b Asset) bool { return b.Name == "cudart-"+a.Name && b.SHA256 != "" })
			if i < 0 {
				continue
			}
			v.Assets = append(v.Assets, release.Assets[i])
		case strings.HasPrefix(m[2], "rocm"):
			v.Key = "rocm"
		case m[2] != "":
			v.Key = m[2]
		case system == "macos" && arch == "arm64":
			v.Key = "metal"
		default:
			v.Key = "cpu"
		}
		out = append(out, v)
	}
	return sortVariants(out)
}

// sortVariants orders variants for display and keeps the first of each key:
// a variant is installed by its key, so two could not be told apart.
func sortVariants(out []Variant) []Variant {
	slices.SortStableFunc(out, func(a, b Variant) int { return rank(a.Key) - rank(b.Key) })
	return slices.CompactFunc(out, func(a, b Variant) bool { return a.Key == b.Key })
}

// Fits, from the one to take to one that has nothing to run on.
const (
	FitBest  = "best"
	FitWorks = "works"
	FitNo    = "no"
)

// Fit says how a variant suits the machine, and what it needs that
// installing it does not bring.
func Fit(key string, accelerators []hw.Accelerator) (fit, note string) {
	has := func(vendor string) bool {
		return slices.ContainsFunc(accelerators, func(a hw.Accelerator) bool {
			if a.Vendor == nil || *a.Vendor != vendor {
				return false
			}
			// An NVIDIA card without a model name is one its driver cannot
			// reach, so CUDA could not either.
			return vendor != "NVIDIA" || a.Model != nil
		})
	}
	nvidia, amd, intel := has("NVIDIA"), has("AMD"), has("Intel")
	switch key {
	case "metal":
		return FitBest, "Uses the GPU of Apple silicon."
	case "cuda13", "cuda12":
		if !nvidia {
			return FitNo, "Needs an NVIDIA GPU, and none was found that answers."
		}
		if key == "cuda13" {
			return FitBest, "For RTX 20, GTX 16 and newer cards, with a driver that supports CUDA 13."
		}
		return FitWorks, "For older cards such as the GTX 10 series, or an older driver."
	case "vulkan":
		const driver = "Needs the GPU's Vulkan driver (on Ubuntu and Debian: sudo apt install mesa-vulkan-drivers for AMD and Intel)."
		if (amd || intel) && !nvidia {
			return FitBest, driver
		}
		if amd || intel || nvidia {
			return FitWorks, driver
		}
		return FitNo, "Needs a GPU, and none was found."
	case "rocm":
		if !amd {
			return FitNo, "Needs an AMD GPU, and none was found."
		}
		return FitWorks, "Needs AMD's ROCm runtime, which is installed separately with sudo."
	case "cpu":
		if nvidia || amd || intel {
			return FitWorks, "Does not use the GPU."
		}
		return FitBest, "Runs on any machine."
	}
	return FitWorks, fmt.Sprintf("Nothing is known about %s.", key)
}

// compareBuilds orders builds by the numbers in their names, so that b9999
// comes before b12977 and v0.9.8 before v0.9.10.
func compareBuilds(a, b string) int {
	for a != "" && b != "" {
		da, db := digitsAt(a), digitsAt(b)
		if da > 0 && db > 0 {
			na, nb := strings.TrimLeft(a[:da], "0"), strings.TrimLeft(b[:db], "0")
			if c := cmp.Or(cmp.Compare(len(na), len(nb)), strings.Compare(na, nb)); c != 0 {
				return c
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			return cmp.Compare(a[0], b[0])
		}
		a, b = a[1:], b[1:]
	}
	return cmp.Compare(len(a), len(b))
}

func digitsAt(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}
