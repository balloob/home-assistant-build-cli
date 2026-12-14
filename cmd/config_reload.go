package cmd

import (
	"context"
	"time"

	"github.com/home-assistant/hab/client"
	log "github.com/sirupsen/logrus"
)

// configReloadEvents maps a config API prefix to the event that Home Assistant
// fires when the reload after a save is done.
var configReloadEvents = map[string]string{
	"config/automation/config/": "automation_reloaded",
	"config/scene/config/":      "scene_reloaded",
}

// configReloadTimeout bounds the wait for the reload after a save.
var configReloadTimeout = 30 * time.Second

type configPoster interface {
	Post(endpoint string, body interface{}) (interface{}, error)
}

// postConfig saves once and waits for evidence of the editor's background reload.
func postConfig(rest configPoster, prefix, id string, config interface{}) (interface{}, error) {
	if prefix == scriptConfigPrefix {
		return postScriptConfig(rest, id, config, verifyScriptActivation)
	}
	if _, ok := configReloadEvents[prefix]; !ok {
		return postConfigAndWait(rest, nil, prefix, id, config)
	}
	ws, err := getWSClient()
	if err != nil {
		return nil, err
	}
	if ws == nil {
		return postConfigAndWait(rest, nil, prefix, id, config)
	}
	defer ws.Close()
	return postConfigAndWait(rest, ws, prefix, id, config)
}

// Scripts have no reload event. Calling script.reload here would race the
// editor's reload, so only read the loaded entity after a successful save.
func postScriptConfig(rest configPoster, id string, config any, verify func(context.Context, string, any) bool) (any, error) {
	result, err := rest.Post(scriptConfigPrefix+id, config)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !verify(ctx, "script."+id, config) {
		const warning = "Script saved, activation unverified."
		noteWarning(warning)
		if getTextMode() {
			log.Warn(warning)
		}
	}
	return result, nil
}

func verifyScriptActivation(ctx context.Context, entityID string, config any) bool {
	ws, err := getWSClientContext(ctx)
	if err != nil || ws == nil {
		return false
	}
	defer func() {
		if err := ws.Close(); err != nil {
			noteWarning("Script connection close failed.")
		}
	}()
	return client.WaitForScriptConfig(ctx, ws, entityID, config)
}

func postConfigAndWait(rest configPoster, subscriber client.EventSubscriber, prefix, id string, config interface{}) (interface{}, error) {
	eventType, ok := configReloadEvents[prefix]
	if !ok || subscriber == nil {
		return rest.Post(prefix+id, config)
	}

	events, unsubscribe, err := subscriber.SubscribeEvents(eventType)
	if err != nil {
		return nil, err
	}
	defer unsubscribe()

	result, err := rest.Post(prefix+id, config)
	if err != nil {
		return nil, err
	}

	select {
	case <-events:
	case <-time.After(configReloadTimeout):
		log.Warnf("Home Assistant did not report %s within %s", eventType, configReloadTimeout)
	}
	return result, nil
}
