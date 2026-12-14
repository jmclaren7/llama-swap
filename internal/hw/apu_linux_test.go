//go:build linux

package hw

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHardware_LinuxAMDMemory(t *testing.T) {
	const carveout, gtt = 2 << 30, 100 << 30
	detect := func(t *testing.T, files map[string]string, uma bool) Accelerator {
		root, dri := t.TempDir(), t.TempDir()
		device := filepath.Join(root, "devices", "0000:c5:00.0")
		require.NoError(t, os.MkdirAll(filepath.Join(device, "drm", "renderD128"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dri, "renderD128"), nil, 0o600))
		if uma {
			require.NoError(t, os.Mkdir(filepath.Join(device, "uma"), 0o755))
		}
		if files["vendor"] == "" {
			files["vendor"] = "0x1002"
		}
		for name, value := range files {
			require.NoError(t, os.WriteFile(filepath.Join(device, name), []byte(value+"\n"), 0o600))
		}
		card := filepath.Join(root, "class", "drm", "card2")
		require.NoError(t, os.MkdirAll(card, 0o755))
		require.NoError(t, os.Symlink(device, filepath.Join(card, "device")))
		got, err := detectDRMSysfsFrom(root, dri)
		require.NoError(t, err)
		require.Len(t, got, 1)
		return got[0].value
	}

	apu := func() map[string]string {
		return map[string]string{"mem_info_vram_total": "2147483648", "mem_info_gtt_total": "107374182400"}
	}
	for name, uma := range map[string]bool{"an APU": true, "an APU on an older kernel": false} {
		t.Run(name, func(t *testing.T) {
			memory := detect(t, apu(), uma).Memory
			assert.Equal(t, "shared_system", memory.Kind)
			assert.EqualValues(t, carveout+gtt, *memory.CapacityBytes)
			assert.EqualValues(t, carveout, *memory.ReservedBytes)
		})
	}

	t.Run("a card with its own memory", func(t *testing.T) {
		files := apu()
		files["mem_info_vram_total"], files["mem_info_vram_vendor"], files["board_info"] = "25769803776", "samsung", "type : cem"
		memory := detect(t, files, false).Memory
		assert.Equal(t, "dedicated", memory.Kind, "what it could borrow from system RAM is not its own")
		assert.EqualValues(t, 24<<30, *memory.CapacityBytes)
		assert.Nil(t, memory.ReservedBytes)
	})

	t.Run("an NVIDIA card that nvidia-smi cannot reach", func(t *testing.T) {
		memory := detect(t, map[string]string{"vendor": "0x10de"}, false).Memory
		assert.Equal(t, "unknown", memory.Kind)
		assert.Nil(t, memory.CapacityBytes)
	})

	t.Run("rocm-smi sees only the reserved part", func(t *testing.T) {
		fromROCm := Accelerator{Memory: AcceleratorMemory{Kind: "dedicated", CapacityBytes: uint64Ptr(carveout)}}
		mergeAccelerator(&fromROCm, detect(t, apu(), true))
		assert.Equal(t, "shared_system", fromROCm.Memory.Kind)
		assert.EqualValues(t, carveout+gtt, *fromROCm.Memory.CapacityBytes)
	})
}
