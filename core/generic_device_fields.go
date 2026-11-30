package core

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// DeviceFieldEdit contains the editable properties of a sensor or control.
// A nil Type identifies a sensor.
type DeviceFieldEdit struct {
	Name   string       `json:"name"`
	Icon   string       `json:"icon"`
	Type   *ControlType `json:"type"`
	Hidden bool         `json:"hidden"`
}

func ValidateDeviceFieldEdits(fields []DeviceFieldEdit, options *ConfigOptions) error {
	sensors, controls := make(map[string]bool), make(map[string]bool)
	existingTypes := make(map[string]ControlType)
	if options != nil && options.Controls != nil {
		for _, control := range *options.Controls {
			existingTypes[control.Name] = control.Type
		}
	}

	for _, field := range fields {
		if strings.TrimSpace(field.Name) == "" {
			return fmt.Errorf("field name is required")
		}
		names := sensors
		kind := "sensor"
		if field.Type != nil {
			names = controls
			kind = "control"
			switch *field.Type {
			case ControlTypeScale, ControlTypeBool, ControlTypeList, ControlTypeDimmable, ControlTypeColour:
			default:
				if existingType, ok := existingTypes[field.Name]; !ok || existingType != *field.Type {
					return fmt.Errorf("unsupported control type %q for %q", *field.Type, field.Name)
				}
			}
		}
		if names[field.Name] {
			return fmt.Errorf("duplicate %s name %q", kind, field.Name)
		}
		names[field.Name] = true
	}
	return nil
}

func updateGenericFields(options *yaml.Node, fields []DeviceFieldEdit, setField func(*yaml.Node, string, any) error) error {
	for _, key := range []string{"sensors", "controls"} {
		existing := make(map[string]*yaml.Node)
		list := yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		shared := false
		for i := 0; i+1 < len(options.Content); i += 2 {
			if options.Content[i].Value != key {
				continue
			}
			source := options.Content[i+1]
			if source.Kind == yaml.AliasNode {
				source = source.Alias
				shared = true
			} else if source.Kind == yaml.SequenceNode {
				list = *source
				list.Content = nil
			}
			for _, node := range source.Content {
				var field struct{ Name string }
				if err := node.Decode(&field); err != nil {
					return err
				}
				existing[field.Name] = node
			}
			break
		}

		for _, field := range fields {
			if (field.Type == nil) != (key == "sensors") {
				continue
			}
			node := existing[field.Name]
			if node == nil {
				node = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			} else if shared || node.Kind == yaml.AliasNode {
				// Make edits local to this row rather than modifying the anchor.
				var values map[string]any
				if err := node.Decode(&values); err != nil {
					return err
				}
				node = &yaml.Node{}
				if err := node.Encode(values); err != nil {
					return err
				}
			}
			for _, property := range []struct {
				key   string
				value any
			}{{"name", field.Name}, {"icon", field.Icon}, {"hidden", field.Hidden}} {
				if err := setField(node, property.key, property.value); err != nil {
					return err
				}
			}
			if field.Type != nil {
				if err := setField(node, "type", *field.Type); err != nil {
					return err
				}
			}
			list.Content = append(list.Content, node)
		}
		if err := setField(options, key, &list); err != nil {
			return err
		}
	}
	// Legacy fields would otherwise return when the last sensor is removed.
	return setField(options, "fields", nil)
}
