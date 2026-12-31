package antigravity

import (
	"context"
	"slices"
	"strings"

	"github.com/tyro668/avora/internal/backend"
)

// agy publishes pinned effort variants as model IDs. Offer only sibling
// variants present in the live catalog, with matching display labels. A lone
// suffix (e.g. gpt-oss-120b-medium) is not evidence of adjustability.
func parseCatalog(available []acpModel, images bool) ([]backend.ModelInfo, error) {
	var ids []string
	labels := map[string]string{}
	for _, model := range available {
		if model.ID == "" || model.Name == "" || strings.ContainsAny(model.ID, " \t\r\n") || labels[model.ID] != "" {
			return nil, backend.Failure("PROTOCOL_MISMATCH")
		}
		ids = append(ids, model.ID)
		labels[model.ID] = model.Name
	}
	if len(ids) == 0 {
		return nil, backend.Failure("AUTH_REQUIRED")
	}
	levels := []struct{ value, label string }{{"none", "None"}, {"minimal", "Minimal"}, {"low", "Low"}, {"medium", "Medium"}, {"high", "High"}, {"xhigh", "XHigh"}, {"max", "Max"}, {"ultra", "Ultra"}}
	groups := map[string][]backend.EffortOption{}
	families, efforts := map[string]string{}, map[string]string{}
	for _, id := range ids {
		for _, level := range levels {
			suffix := "-" + level.value
			labelSuffix := " (" + level.label + ")"
			if !strings.HasSuffix(id, suffix) || !strings.HasSuffix(labels[id], labelSuffix) {
				continue
			}
			family := strings.TrimSuffix(id, suffix) + "\t" + strings.TrimSuffix(labels[id], labelSuffix)
			families[id], efforts[id] = family, level.value
			groups[family] = append(groups[family], backend.EffortOption{Value: level.value, Model: id})
		}
	}
	models := make([]backend.ModelInfo, 0, len(ids))
	for _, id := range ids {
		info := backend.ModelInfo{ID: id, ReasoningKnown: true, ReasoningEfforts: []backend.EffortOption{}}
		if images {
			info.InputModalities = []string{"text", "image"}
		}
		if siblings := groups[families[id]]; len(siblings) > 1 {
			info.DefaultReasoningEffort = efforts[id]
			// Stable presentation order, independent of the CLI's model order.
			for _, level := range levels {
				for _, option := range siblings {
					if option.Value == level.value {
						info.ReasoningEfforts = append(info.ReasoningEfforts, option)
					}
				}
			}
		}
		models = append(models, info)
	}
	return models, nil
}

type acpModel struct {
	ID   string `json:"modelId"`
	Name string `json:"name"`
}

type session struct {
	SessionID string `json:"sessionId"`
	Models    struct {
		Current   string     `json:"currentModelId"`
		Available []acpModel `json:"availableModels"`
	} `json:"models"`
}

// Discovery uses a short-lived server. Health checks never borrow a busy
// task's process or leave an unowned process behind.
func (a *Adapter) Catalog(ctx context.Context) ([]backend.ModelInfo, error) {
	s, err := a.open(ctx, nil, nil)
	if err != nil {
		return nil, err
	}
	defer s.Release()
	return s.catalog, nil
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

func (a *Adapter) LoginStatus(ctx context.Context) backend.LoginStatus {
	return backend.LoginFromModels(ctx, Definition(), a.Models)
}
