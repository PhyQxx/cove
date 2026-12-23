package agent

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// ProbeZCodeCatalog opens an empty CLI session in a temporary workspace.
// No prompt, tool invocation, model change, or login is performed.
func ProbeZCodeCatalog(ctx context.Context, bin string) ([]ModelChoice, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "cove-zcode-discovery-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	var info zcodeSessionInfo
	req := RunRequest{Provider: ProviderZCode, WorktreePath: dir,
		Mode: DefaultPermissionMode(ProviderZCode), NoTools: true, Ephemeral: true,
		zcodeCatalogProbe: func(v zcodeSessionInfo) { info = v },
	}
	h, err := startZCodeAppServerWithArgs(ctx, bin, buildZCodeAppServerArgs(req), req, func(Event) {})
	if err != nil {
		return nil, err
	}
	select {
	case <-h.Done():
	case <-ctx.Done():
		h.Cancel()
		<-h.Done()
		return nil, ctx.Err()
	}
	if info.AvailableModels == nil {
		return nil, fmt.Errorf("ZCode did not advertise a model registry")
	}
	return zcodeLiveModelChoices(info), nil
}

func zcodeLiveModelChoices(info zcodeSessionInfo) []ModelChoice {
	cache, _ := FetchZCodeModels()
	out := make([]ModelChoice, 0, len(info.AvailableModels)+1)
	for _, ref := range info.AvailableModels {
		id := ref.ProviderID + "::" + ref.ModelID
		choice := ModelChoice{ID: id, Label: ref.ModelID, SourceName: ref.ProviderID, IconKind: inferIconKindWithFallback(ref.ModelID, ref.ModelID, "zcode")}
		if zcodeCodingPlan(ref.ProviderID) {
			choice.SourceLabelKey = zcodePlanLabelKey
			choice.SourceName = ""
		}
		for _, hint := range cache {
			if strings.EqualFold(hint.ID, id) {
				choice = hint
				choice.ID = id
				break
			}
		}
		out = append(out, choice)
	}
	// CLI default is only selectable if its exact model was advertised.
	for _, ch := range out {
		if ch.ID == info.Current.ProviderID+"::"+info.Current.ModelID {
			out = append([]ModelChoice{DefaultModels(ProviderZCode)[0]}, out...)
			break
		}
	}
	return out
}
