package cmd

import (
	"errors"
	"testing"

	"github.com/home-assistant/hab/client"
)

type entityListStore struct {
	client.WebSocketAPI
	registryErr, devicesErr, areasErr error
}

func (s entityListStore) EntityRegistryList() ([]any, error) {
	return []any{map[string]any{"entity_id": "sensor.sun_next_dawn", "device_id": "sun"}}, s.registryErr
}
func (entityListStore) GetStates() ([]any, error)            { return nil, nil }
func (s entityListStore) DeviceRegistryList() ([]any, error) { return nil, s.devicesErr }
func (s entityListStore) AreaRegistryList() ([]any, error)   { return nil, s.areasErr }

func TestFetchEntityListRegistryErrors(t *testing.T) {
	down := errors.New("registry down")
	for _, tt := range []struct {
		name            string
		store           entityListStore
		filter          entityFilterCriteria
		needDeviceNames bool
		wantErr         bool
		wantPartial     bool
	}{
		{"area filter needs devices", entityListStore{devicesErr: down}, entityFilterCriteria{Area: "kitchen"}, false, true, false},
		{"floor filter needs devices", entityListStore{devicesErr: down}, entityFilterCriteria{Floor: "ground"}, false, true, false},
		{"floor filter needs areas", entityListStore{areasErr: down}, entityFilterCriteria{Floor: "ground"}, false, true, false},
		{"device filter needs no devices", entityListStore{devicesErr: down}, entityFilterCriteria{Device: "sun"}, false, false, false},
		{"device names fall back", entityListStore{devicesErr: down}, entityFilterCriteria{}, true, false, true},
		{"no failure", entityListStore{}, entityFilterCriteria{}, true, false, false},
		{"registry error skips the fallback", entityListStore{registryErr: down, devicesErr: errors.New("other")}, entityFilterCriteria{}, true, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resetExecutionMetadata()
			registry, _, _, _, err := fetchEntityList(tt.store, tt.filter, tt.needDeviceNames)
			if errors.Is(err, down) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && (err != nil || len(registry) != 1) {
				t.Fatalf("err = %v, registry = %v", err, registry)
			}
			if partial := getExecutionMetadata()["partial_result"] == true; partial != tt.wantPartial {
				t.Fatalf("partial_result = %v, want %v", partial, tt.wantPartial)
			}
		})
	}
}
