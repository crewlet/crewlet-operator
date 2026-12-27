package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// SettingReferenceError is a Tier A asked for with a class whose engine
// settings (spec.engine.settings) hold a ${NAME} reference. Crewlet expands
// one from the pod's environment at every start and refuses to start where it
// names nothing, and `crewlet validate`, which judges the settings before a
// pod starts with them, reads no environment and so passes it.
type SettingReferenceError struct {
	// Names are the settings that hold one, sorted.
	Names []string
}

func (e *SettingReferenceError) Error() string {
	return "a ${NAME} reference in the engine settings " + strings.Join(e.Names, ", ")
}

// SettingReferences are the names of the engine settings whose value holds a
// ${NAME} reference, sorted.
func SettingReferences(settings []v1alpha1.EngineSetting) ([]string, error) {
	var names []string
	for _, setting := range settings {
		// Decoded and written again: Crewlet reads the value once its JSON
		// escapes are gone, so "\u0024{NAME}" is a reference too.
		var value any
		encoded, err := json.Marshal(setting.Value)
		if err == nil {
			err = json.Unmarshal(encoded, &value)
		}
		if err == nil {
			encoded, err = json.Marshal(value)
		}
		if err != nil {
			return nil, fmt.Errorf("reading the engine setting %s: %w", setting.Name, err)
		}
		if HoldsReference(string(encoded)) {
			names = append(names, string(setting.Name))
		}
	}
	slices.Sort(names)
	return names, nil
}

// seatPodSettings are the class's engine settings that a seat pod starts with:
// all but those of the API, which it does not serve, so that a change of one
// restarts the data pods alone.
func seatPodSettings(class *v1alpha1.EngineClass) []v1alpha1.EngineSetting {
	var settings []v1alpha1.EngineSetting
	for _, setting := range class.Spec.Engine.Settings {
		if !strings.HasPrefix(string(setting.Name), "api.") {
			settings = append(settings, setting)
		}
	}
	return settings
}

// withSettings is an encoded Tier A with the engine settings in it, each at the
// place its name gives. With none the document stays as it is.
//
// No name the API admits is a place the operator writes
// (TestSettingsAreNothingTheOperatorRenders), so a place already taken is an
// error rather than one value over the other. It fails with a
// *SettingReferenceError when a value holds a ${NAME} reference.
func withSettings(encoded []byte, settings []v1alpha1.EngineSetting) ([]byte, error) {
	if len(settings) == 0 {
		return encoded, nil
	}
	if names, err := SettingReferences(settings); err != nil {
		return nil, err
	} else if len(names) > 0 {
		return nil, &SettingReferenceError{Names: names}
	}
	doc := map[string]any{}
	dec := json.NewDecoder(bytes.NewReader(encoded))
	// A number is written as it was: a float64 holds no int64 past 2^53.
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	for _, setting := range settings {
		block := doc
		keys := strings.Split(string(setting.Name), ".")
		last := len(keys) - 1
		for _, key := range keys[:last] {
			if _, ok := block[key]; !ok {
				block[key] = map[string]any{}
			}
			inner, ok := block[key].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("the engine setting %s lies under %s, which holds a value", setting.Name, key)
			}
			block = inner
		}
		if _, taken := block[keys[last]]; taken {
			return nil, fmt.Errorf("the engine setting %s is one the operator writes itself", setting.Name)
		}
		block[keys[last]] = setting.Value
	}
	return json.Marshal(doc)
}
