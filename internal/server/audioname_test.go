package server

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServer_AudioModelAlias(t *testing.T) {
	cfg, err := config.LoadConfigFromReader(strings.NewReader(`
models:
  kokoro:
    cmd: audiocpp_server --port ${PORT} --task tts --family kokoro_tts --model-id kokoro-id --model /m/k.gguf
    aliases: [tts-1]
  parakeet:
    cmd: audiocpp_server --port ${PORT} --task asr --family parakeet_tdt --model-id=parakeet --model /m/p.gguf
    aliases: [whisper-1]
  named:
    cmd: audiocpp_server --port ${PORT} --task tts --family kokoro_tts --model-id named --model /m/k.gguf
    useModelName: chosen
    aliases: [tts-2]
  several:
    cmd: audiocpp_server --port ${PORT} --config /m/server.json --model-id first --threads 8
    aliases: [second]
  chat:
    cmd: llama-server --port ${PORT} -m /m/c.gguf
    aliases: [gpt]
`))
	require.NoError(t, err)

	sent := func(mw func(http.Handler) http.Handler, r *http.Request) string {
		got := ""
		mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
				got = r.FormValue("model")
				return
			}
			body, _ := io.ReadAll(r.Body)
			got = string(body)
		})).ServeHTTP(httptest.NewRecorder(), r)
		return got
	}
	json := func(model string) string {
		r := httptest.NewRequest(http.MethodPost, "/v1/audio/speech", strings.NewReader(`{"model":"`+model+`"}`))
		r.Header.Set("Content-Type", "application/json")
		return sent(CreateFilterMiddleware(cfg), r)
	}
	for asked, want := range map[string]string{
		"tts-1":  "kokoro-id",
		"kokoro": "kokoro-id",
		"tts-2":  "chosen",
		"second": "second",
		"gpt":    "gpt",
	} {
		assert.Equal(t, `{"model":"`+want+`"}`, json(asked), asked)
	}

	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	require.NoError(t, w.WriteField("model", "whisper-1"))
	require.NoError(t, w.Close())
	r := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", &form)
	r.Header.Set("Content-Type", w.FormDataContentType())
	assert.Equal(t, "parakeet", sent(CreateFormFilterMiddleware(cfg), r))

	assert.Empty(t, cfg.Models["kokoro"].UseModelName, "the loaded config is left as it is")
}
