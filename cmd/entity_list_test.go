package cmd

import (
	"errors"
	"testing"

	"github.com/home-assistant/hab/client"
)

type entityListStore struct {
	client.WebSocketAPI
	devicesErr, areasErr error
}

func (entityListStore) EntityRegistryList() ([]any, error) {
	return []any{map[string]any{"entity_id": "sensor.sun_next_dawn", "device_id": "sun"}}, nil
}
func (entityListStore) GetStates() ([]any, error) { return nil, nil }
func (s entityListStore) DeviceRegistryList() ([]any, error) {
	return nil, s.devicesErr
}
func (s entityListStore) AreaRegistryList() ([]any, error) { return nil, s.areasErr }

func TestFetchEntityListRegistryErrors(t *testing.T) {
	down := errors.New("registry down")
	for _, tt := range []struct {
		name     string
		store    entityListStore
		filter   entityFilterCriteria
		textMode bool
		wantErr  bool
	}{
		{"device filter needs devices", entityListStore{devicesErr: down}, entityFilterCriteria{Device: "sun"}, false, true},
		{"area filter needs devices", entityListStore{devicesErr: down}, entityFilterCriteria{Area: "kitchen"}, false, true},
		{"floor filter needs devices", entityListStore{devicesErr: down}, entityFilterCriteria{Floor: "ground"}, false, true},
		{"floor filter needs areas", entityListStore{areasErr: down}, entityFilterCriteria{Floor: "ground"}, false, true},
		{"text grouping falls back", entityListStore{devicesErr: down}, entityFilterCriteria{}, true, false},
		{"disabled names fall back", entityListStore{devicesErr: down}, entityFilterCriteria{IncludeDisabled: true}, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resetExecutionMetadata()
			registry, _, _, _, err := fetchEntityList(tt.store, tt.filter, tt.textMode)
			if tt.wantErr {
				if !errors.Is(err, down) {
					t.Fatalf("err = %v, want %v", err, down)
				}
				return
			}
			if err != nil || len(registry) != 1 {
				t.Fatalf("err = %v, registry = %v", err, registry)
			}
			if getExecutionMetadata()["partial_result"] != true {
				t.Fatal("expected a fallback note for the missing device names")
			}
		})
	}
}
