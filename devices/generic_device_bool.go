package devices

import (
	"strings"

	"github.com/PhilGruber/dimmy/core"
)

type boolControlObservation struct {
	on, off string
	other   bool
}

func (d *GenericDevice) observeBoolControl(key string, value any) []string {
	if d.boolObservations == nil {
		d.boolObservations = make(map[string]boolControlObservation)
	}
	observation := d.boolObservations[key]
	if observation.other {
		return nil
	}

	text, _ := value.(string)
	switch {
	case strings.EqualFold(text, "on"):
		if observation.on == "" {
			observation.on = text
		}
	case strings.EqualFold(text, "off"):
		if observation.off == "" {
			observation.off = text
		}
	default:
		observation = boolControlObservation{other: true}
	}
	d.boolObservations[key] = observation

	if observation.other {
		return nil
	}
	on, off := observation.on, observation.off
	// Infer the unobserved token's casing until we see it on the wire.
	if on == "" {
		on = matchBoolValueCase("on", off)
	}
	if off == "" {
		off = matchBoolValueCase("off", on)
	}
	return []string{on, off}
}

func matchBoolValueCase(value, observed string) string {
	if observed[1] == 'N' || observed[1] == 'F' {
		value = value[:1] + strings.ToUpper(value[1:])
	}
	if observed[0] == 'O' {
		value = "O" + value[1:]
	}
	return value
}

func boolControlValues(control core.Control) (on, off string, ok bool) {
	if control.Type == core.ControlTypeBool {
		switch values := control.Values.(type) {
		case []string:
			if len(values) == 2 {
				return values[0], values[1], true
			}
		case []any:
			if len(values) == 2 {
				on, onOK := values[0].(string)
				off, offOK := values[1].(string)
				return on, off, onOK && offOK
			}
		}
	}
	return "", "", false
}

func valueForBoolControl(control core.Control, value any, send bool) any {
	on, off, custom := boolControlValues(control)
	if send {
		text, _ := value.(string)
		switch strings.ToLower(text) {
		case "true":
			value = true
		case "false":
			value = false
		case "on", "1", "100":
			if custom {
				value = true
			}
		case "off", "0":
			if custom {
				value = false
			}
		}
	}
	if !custom {
		return value
	}
	switch value := value.(type) {
	case bool:
		if value {
			return on
		}
		return off
	case string:
		if strings.EqualFold(value, on) {
			return on
		}
		if strings.EqualFold(value, off) {
			return off
		}
	}
	return value
}

func (d *GenericDevice) isRelativeControlRequest(request core.SwitchRequest) bool {
	if request.Value == "" || (request.Value[0] != '+' && request.Value[0] != '-') {
		return false
	}
	if index := d.controlIndex(request.Key); index >= 0 {
		on, off, custom := boolControlValues(d.Controls[index])
		if custom && (strings.EqualFold(request.Value, on) || strings.EqualFold(request.Value, off)) {
			return false
		}
	}
	return true
}
