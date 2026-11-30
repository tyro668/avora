package codex

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"slices"
	"strings"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/httpapi"
	"github.com/tyro668/avora/internal/lmbp"
)

type inputItem struct {
	Type   string `json:"type"`
	Text   string `json:"text,omitempty"`
	Path   string `json:"path,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Numbered references preserve the position of each attachment, including
// images returned by a historical tool. Only native image items carry pixels.
func codexInput(dir string, messages []lmbp.Message, supportsImages bool, tools *backend.ClientTools) ([]inputItem, error) {
	transcript := slices.Clone(messages)
	input := []inputItem{{Type: "text"}}
	for i := range transcript {
		content := &transcript[i].Content
		content.Parts = slices.Clone(content.Parts)
		for j, part := range content.Parts {
			if part.ImageURL == nil {
				continue
			}
			if !supportsImages {
				return nil, backend.Failure("CAPABILITY_UNSUPPORTED: selected Codex model does not accept images")
			}
			path, err := writeInputImage(dir, part.ImageURL.URL)
			if err != nil {
				return nil, err
			}
			content.Parts[j] = lmbp.ContentPart{Type: "text", Text: fmt.Sprintf("[Image %d]", len(input))}
			input = append(input, inputItem{Type: "localImage", Path: path, Detail: part.ImageURL.Detail})
		}
	}
	prompt, err := tools.Prompt(transcript)
	if err != nil {
		return nil, err
	}
	input[0].Text = prompt
	return input, nil
}

// The task owns dir and removes it when the app-server exits. Passing a
// private file keeps full-size screenshots out of the bounded JSON-RPC frame.
func writeInputImage(dir, uri string) (string, error) {
	if !strings.HasPrefix(uri, "data:") {
		return "", backend.Failure("CAPABILITY_UNSUPPORTED: Codex accepts inline (data:) images only")
	}
	mediaType, data, ok := httpapi.ParseDataURI(uri)
	if !ok || !strings.HasPrefix(mediaType, "image/") || data == "" {
		return "", backend.Failure("BAD_REQUEST: expected a base64 image data URI")
	}
	if len(data) > base64.StdEncoding.EncodedLen(lmbp.MaxBlobBytes) {
		return "", backend.Failure("PAYLOAD_TOO_LARGE: image exceeds the LMBP blob limit")
	}
	pattern := "image-*"
	if exts, _ := mime.ExtensionsByType(mediaType); len(exts) > 0 {
		pattern += exts[0]
	}
	file, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	size, err := io.Copy(file, base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
	closeErr := file.Close()
	var invalid base64.CorruptInputError
	switch {
	case errors.As(err, &invalid), errors.Is(err, io.ErrUnexpectedEOF), err == nil && size == 0:
		return "", backend.Failure("BAD_REQUEST: invalid base64 image data")
	case err != nil:
		return "", err
	case closeErr != nil:
		return "", closeErr
	case size > lmbp.MaxBlobBytes:
		return "", backend.Failure("PAYLOAD_TOO_LARGE: image exceeds the LMBP blob limit")
	}
	return file.Name(), nil
}
