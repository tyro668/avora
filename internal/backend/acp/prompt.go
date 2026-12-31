package acp

import (
	"encoding/base64"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/httpapi"
	"github.com/tyro668/avora/internal/lmbp"
)

type Block struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	Data string `json:"data,omitempty"`
	MIME string `json:"mimeType,omitempty"`
}

func MakePrompt(messages []lmbp.Message, render func([]lmbp.Message) (string, error)) ([]Block, int, error) {
	transcript := slices.Clone(messages)
	blocks := []Block{{Type: "text"}}
	total, encoded := int64(0), 0
	for i := range transcript {
		content := &transcript[i].Content
		content.Parts = slices.Clone(content.Parts)
		for j, p := range content.Parts {
			if p.ImageURL == nil {
				continue
			}
			if !strings.HasPrefix(p.ImageURL.URL, "data:") {
				return nil, 0, backend.Failure("CAPABILITY_UNSUPPORTED")
			}
			mime, data, ok := httpapi.ParseDataURI(p.ImageURL.URL)
			if !ok || !strings.HasPrefix(mime, "image/") || data == "" || strings.ContainsAny(data, "\r\n") {
				return nil, 0, backend.Failure("BAD_REQUEST")
			}
			if len(data) > base64.StdEncoding.EncodedLen(lmbp.MaxBlobBytes) {
				return nil, 0, backend.Failure("PAYLOAD_TOO_LARGE")
			}
			n, err := io.Copy(io.Discard, base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
			if err != nil || n == 0 {
				return nil, 0, backend.Failure("BAD_REQUEST")
			}
			total += n
			encoded += len(data)
			if n > lmbp.MaxBlobBytes || total > lmbp.MaxTaskBlobBytes {
				return nil, 0, backend.Failure("PAYLOAD_TOO_LARGE")
			}
			content.Parts[j] = lmbp.ContentPart{Type: "text", Text: fmt.Sprintf("[Image %d]", len(blocks))}
			blocks = append(blocks, Block{Type: "image", MIME: mime, Data: data})
		}
	}
	text, err := render(transcript)
	if err != nil {
		return nil, 0, err
	}
	blocks[0].Text = text
	return blocks, encoded, nil
}
