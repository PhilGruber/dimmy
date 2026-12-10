package devices

import (
	"testing"

	"github.com/PhilGruber/dimmy/core"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestGenericBoolControlValues(t *testing.T) {
	var config core.DeviceConfig
	require.NoError(t, yaml.Unmarshal([]byte(`
topic: zigbee/switch
options:
  controls:
    - name: state
      type: bool
      values: ["ON", "OFF"]
`), &config))

	device := NewDevice(config)
	client := &recordingClient{}
	for _, command := range []string{"true", "100", "off", "0"} {
		device.ProcessRequest(core.SwitchRequest{Key: "state", Value: command})
		device.PublishValue(client)
	}
	device.SetReceiverValue("state", true)
	device.PublishValue(client)
	require.Equal(t, []map[string]any{
		{"state": "ON"},
		{"state": "ON"},
		{"state": "OFF"},
		{"state": "OFF"},
		{"state": "ON"},
	}, client.messages)

	handler := device.GetMessageHandler(nil, device)
	handler(nil, &mockMessage{payload: []byte(`{"state":"oFf"}`)})
	require.Equal(t, "OFF", device.getControlValue("state"))
	require.False(t, device.Controls[0].NeedsSending)
}

func TestGenericBoolControlUsesNativeValuesByDefault(t *testing.T) {
	controls := []core.Control{{Name: "state", Type: core.ControlTypeBool}}
	device := NewDevice(core.DeviceConfig{Options: &core.ConfigOptions{Controls: &controls}})
	client := &recordingClient{}
	device.SetReceiverValue("state", true)
	device.PublishValue(client)
	device.ProcessRequest(core.SwitchRequest{Key: "state", Value: "false"})
	device.PublishValue(client)
	require.Equal(t, []map[string]any{{"state": true}, {"state": false}}, client.messages)
}

func TestGenericBoolControlAcceptsCustomTokens(t *testing.T) {
	controls := []core.Control{{Name: "state", Type: core.ControlTypeBool, Values: []string{"0", "-Disabled"}}}
	device := NewDevice(core.DeviceConfig{Options: &core.ConfigOptions{Controls: &controls}})
	client := &recordingClient{}
	for _, command := range []string{"100", "0", "-disabled"} {
		device.ProcessRequest(core.SwitchRequest{Key: "state", Value: command})
		device.PublishValue(client)
	}
	require.Equal(t, []map[string]any{{"state": "0"}, {"state": "-Disabled"}, {"state": "-Disabled"}}, client.messages)
}

func TestDiscoverGenericBoolControl(t *testing.T) {
	device := NewDeviceFromMessage("zigbee/switch", map[string]any{
		"relay":  "oFF",
		"mode":   "standby",
		"status": "on standby",
		"action": "on",
	})
	require.ElementsMatch(t, []string{"relay", "action"}, device.GetReceivers())
	require.Equal(t, []string{"oN", "oFF"}, device.Controls[device.controlIndex("relay")].Values)

	device.UpdateFromMessage(map[string]any{"relay": "On", "mode": "on", "action": "hold"})
	require.Equal(t, []string{"relay"}, device.GetReceivers())
	require.ElementsMatch(t, []string{"relay", "action"}, device.GetTriggers())
	require.Equal(t, []string{"On", "oFF"}, device.Controls[0].Values)
	require.Equal(t, core.ControlTypeBool, device.Controls[0].Type)

	device.UpdateFromMessage(map[string]any{"relay": "toggle"})
	require.Empty(t, device.GetControls())
	require.Empty(t, device.GetReceivers())
	require.Equal(t, []string{"action"}, device.GetTriggers())
}
