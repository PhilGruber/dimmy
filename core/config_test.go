package core

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestSaveRulesConfigClosesTemporaryFiles(t *testing.T) {
	if _, err := os.ReadDir("/proc/self/fd"); err != nil {
		t.Skip("requires procfs")
	}
	previous := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(previous)
	directory := t.TempDir()
	filename := filepath.Join(directory, "rules.yaml")
	for i := 0; i < 20; i++ {
		require.NoError(t, SaveRulesConfig(filename, []RuleConfig{}))
	}
	entries, err := os.ReadDir("/proc/self/fd")
	require.NoError(t, err)
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		if err == nil {
			require.False(t, strings.HasPrefix(target, directory+"/"), "leaked descriptor for %s", target)
		}
	}
}

func TestAddDeviceToConfig(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "dimmyd.conf.yaml")
	err := os.WriteFile(filename, []byte("mqtt_server: localhost\ncustom_setting: keep-me\ndevices:\n  - name: existing\n    type: sensor\n    topic: sensors/existing\n"), 0o640)
	require.NoError(t, err)

	sensors := []Sensor{{Name: "temperature", Icon: "temp"}}
	err = AddDeviceToConfig(filename, DeviceConfig{
		Name:  "Kitchen Sensor",
		Type:  "device",
		Topic: "zigbee/kitchen",
		Options: &ConfigOptions{
			Sensors: &sensors,
		},
	})
	require.NoError(t, err)

	data, err := os.ReadFile(filename)
	require.NoError(t, err)

	var config struct {
		CustomSetting string         `yaml:"custom_setting"`
		Devices       []DeviceConfig `yaml:"devices"`
	}
	require.NoError(t, yaml.Unmarshal(data, &config))
	require.Equal(t, "keep-me", config.CustomSetting)
	require.Len(t, config.Devices, 2)
	require.Equal(t, "Kitchen Sensor", config.Devices[1].Name)
	require.Equal(t, "zigbee/kitchen", config.Devices[1].Topic)
	require.Equal(t, "temperature", (*config.Devices[1].Options.Sensors)[0].Name)

	info, err := os.Stat(filename)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o640), info.Mode().Perm())
}

func TestMQTTCredentialsConfig(t *testing.T) {
	for _, tc := range []struct{ name, document, username, password string }{
		{"anonymous", "mqtt_server: localhost\n", "", ""},
		{"authenticated", "mqtt_server: localhost\nmqtt_username: dimmy\nmqtt_password: 'secret:# with spaces'\n", "dimmy", "secret:# with spaces"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var config ServerConfig
			require.NoError(t, yaml.Unmarshal([]byte(tc.document), &config))
			require.Equal(t, tc.username, config.MqttUsername)
			require.Equal(t, tc.password, config.MqttPassword)
		})
	}
}

func TestDeviceProtocolConfig(t *testing.T) {
	for _, input := range []string{
		"protocol: cbus\n",
		"transformer: cbus\n",
		"protocol: cbus\ntransformer: zigbee\n",
	} {
		var config DeviceConfig
		require.NoError(t, yaml.Unmarshal([]byte(input), &config))
		require.Equal(t, "cbus", config.Protocol)
		data, err := yaml.Marshal(config)
		require.NoError(t, err)
		require.Contains(t, string(data), "protocol: cbus")
		require.NotContains(t, string(data), "transformer:")
	}
}

func TestLoadLightTypes(t *testing.T) {
	for _, tc := range []struct{ input, protocol string }{
		{"type: light", "zigbee"},
		{"type: zlight", "zigbee"},
		{"type: zlight\nprotocol: cbus", "cbus"},
		{"type: light\nprotocol: tasmota", "tasmota"},
		{"type: zlight\ntransformer: zigbee", "zigbee"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			var config DeviceConfig
			require.NoError(t, yaml.Unmarshal([]byte(tc.input), &config))
			require.Equal(t, "light", config.Type)
			require.Equal(t, tc.protocol, config.Protocol)
			data, err := yaml.Marshal(config)
			require.NoError(t, err)
			require.Contains(t, string(data), "type: light")
		})
	}
}
