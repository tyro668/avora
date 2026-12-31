package grokbuild

import (
	"context"
	"slices"
	"strings"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/acp"
)

func (a *Adapter) Models(ctx context.Context) ([]string, error) {
	models, err := a.Catalog(ctx)
	return backend.ModelIDs(models), err
}

func (a *Adapter) Catalog(ctx context.Context) ([]backend.ModelInfo, error) {
	var t turn
	l, err := acp.Discover(ctx, "grok", a.start, t.create)
	if err != nil {
		return nil, err
	}
	defer l.Release()
	return t.catalog, nil
}

func (a *Adapter) Probe(ctx context.Context) backend.Health {
	var models []backend.ModelInfo
	h := backend.ProbeCLI(ctx, a.config, func(ctx context.Context) ([]string, error) {
		var err error
		models, err = a.Catalog(ctx)
		return backend.ModelIDs(models), err
	})
	for _, m := range models {
		if slices.Contains(m.InputModalities, "image") {
			h.VisionModels = append(h.VisionModels, m.ID)
		}
	}
	return h
}

type configOption struct {
	ID           string
	CurrentValue string
}

type session struct {
	SessionID string
	Models    struct {
		Current   string `json:"currentModelId"`
		Available []struct {
			ID   string `json:"modelId"`
			Meta struct {
				Supports *bool  `json:"supportsReasoningEffort"`
				Effort   string `json:"reasoningEffort"`
				Efforts  []struct {
					ID      string `json:"id"`
					Value   string `json:"value"`
					Default bool   `json:"default"`
				} `json:"reasoningEfforts"`
			} `json:"_meta"`
		} `json:"availableModels"`
	} `json:"models"`
}

func (s *session) catalog(images bool) ([]backend.ModelInfo, error) {
	if len(s.Models.Available) == 0 {
		return nil, backend.Failure("PROTOCOL_MISMATCH")
	}
	var models []backend.ModelInfo
	seen := map[string]bool{}
	for _, m := range s.Models.Available {
		if m.ID == "" || strings.ContainsAny(m.ID, " \t\r\n") || seen[m.ID] {
			return nil, backend.Failure("PROTOCOL_MISMATCH")
		}
		seen[m.ID] = true
		info := backend.ModelInfo{ID: m.ID, ReasoningKnown: m.Meta.Supports != nil, ReasoningEfforts: []backend.EffortOption{}}
		if images {
			info.InputModalities = []string{"text", "image"}
		}
		if m.Meta.Supports != nil && *m.Meta.Supports {
			info.DefaultReasoningEffort = m.Meta.Effort
			for _, e := range m.Meta.Efforts {
				v := e.Value
				if v == "" {
					v = e.ID
				}
				if v == "" {
					continue
				}
				info.ReasoningEfforts = append(info.ReasoningEfforts, backend.EffortOption{Value: v})
				if e.Default {
					info.DefaultReasoningEffort = v
				}
			}
		}
		models = append(models, info)
	}
	return models, nil
}
