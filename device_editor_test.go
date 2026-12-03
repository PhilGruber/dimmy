package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PhilGruber/dimmy/core"
	dimmyDevices "github.com/PhilGruber/dimmy/devices"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestDeviceEditor(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(filename, []byte("devices:\n  - name: lamp\n    type: light\n    topic: cmnd/lamp\n    room: Bedroom\n    options:\n      min: 10\n"), 0600))
	s := &Server{config: &core.ServerConfig{Filename: filename}}
	page := httptest.NewRecorder()
	s.EditDevices("html").ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/devices/edit", nil))
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), `id="save-device-form"`)
	require.Contains(t, page.Body.String(), `data-icon-value="💡"`)
	require.NotContains(t, page.Body.String(), `data-icon-value="%f0%9f%92%a1"`)
	require.Contains(t, page.Body.String(), `"Name":"lamp"`)
	require.Contains(t, page.Body.String(), `<option value="Bedroom">`)
	list := httptest.NewRecorder()
	s.EditDevices("html").ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/devices", nil))
	require.Equal(t, http.StatusOK, list.Code)
	for _, property := range []string{"Label", "MQTT topic", "Type", "Protocol", "Icon"} {
		require.Contains(t, list.Body.String(), "<th>"+property+"</th>")
	}
	require.NotContains(t, list.Body.String(), "<th>Hidden</th>")
	require.NotContains(t, list.Body.String(), "<th>Name</th>")
	require.NotContains(t, list.Body.String(), "<th>Room</th>")
	require.Contains(t, list.Body.String(), `href="/devices/edit?name=lamp"`)
	require.NotContains(t, list.Body.String(), `id="save-device-form"`)
	for _, tc := range []struct {
		name, typ, protocol string
		status              int
	}{
		{"missing", "light", "zigbee", http.StatusNotFound},
		{"lamp", "invalid", "zigbee", http.StatusBadRequest},
		{"lamp", "light", "invalid", http.StatusBadRequest},
		{"lamp", "light", "cbus", http.StatusOK},
	} {
		form := url.Values{"name": {tc.name}, "type": {tc.typ}, "protocol": {tc.protocol}, "room": {"Kitchen"}}
		req := httptest.NewRequest(http.MethodPost, "/devices/edit/save", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res := httptest.NewRecorder()
		s.SaveDeviceEdits().ServeHTTP(res, req)
		require.Equal(t, tc.status, res.Code, res.Body.String())
	}
	devices, err := core.LoadConfiguredDevices(filename)
	require.NoError(t, err)
	require.Equal(t, "Kitchen", devices[0].Room)
	require.Equal(t, "cbus", devices[0].Protocol)
	require.Equal(t, 10, *devices[0].Options.Min)
	page = httptest.NewRecorder()
	s.EditDevices("html").ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/devices/edit", nil))
	require.Contains(t, page.Body.String(), `"Room":"Kitchen"`)
	for _, bounds := range []url.Values{
		{"min": {"bad"}, "max": {"200"}},
		{"min": {"200"}, "max": {"10"}},
		{"min": {"1.5"}, "max": {"100"}},
		{"min": {"0"}, "max": {"0"}},
		{"min": {""}, "max": {""}},
	} {
		bounds.Set("name", "lamp")
		bounds.Set("type", "light")
		bounds.Set("protocol", "cbus")
		bounds.Set("room", "Kitchen")
		bounds.Set("label", "Desk light")
		bounds.Set("icon", "💡")
		bounds.Set("hidden", "true")
		req := httptest.NewRequest(http.MethodPost, "/devices/edit/save", strings.NewReader(bounds.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res := httptest.NewRecorder()
		s.SaveDeviceEdits().ServeHTTP(res, req)
		if bounds.Get("min") != "0" && bounds.Get("min") != "" {
			require.Equal(t, http.StatusBadRequest, res.Code)
		} else {
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		}
	}
	devices, err = core.LoadConfiguredDevices(filename)
	require.NoError(t, err)
	require.Equal(t, "Desk light", devices[0].Label)
	require.Equal(t, "💡", devices[0].Icon)
	require.True(t, *devices[0].Options.Hidden)
	require.Nil(t, devices[0].Options.Min)
	require.Nil(t, devices[0].Options.Max)
}

func TestDeviceIconChoices(t *testing.T) {
	webroot := t.TempDir()
	dir := filepath.Join(webroot, "assets", "icons")
	require.NoError(t, os.MkdirAll(dir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "air conditioner.png"), []byte("image"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("text"), 0644))
	choices := deviceIconChoices(webroot)
	require.Contains(t, choices, deviceIconChoice{Value: "💡"})
	require.Contains(t, choices, deviceIconChoice{Value: "air conditioner.png", URL: "/assets/icons/air%20conditioner.png"})
	for _, choice := range choices {
		require.NotEqual(t, "notes.txt", choice.Value)
	}
}

func TestEditGroupMembers(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(filename, []byte(`devices:
  - name: group
    type: group
    options:
      hidden: true
      devices: [lamp]
  - name: lamp
    type: light
  - name: zigbee-lamp
    type: zlight
  - name: sensor
    type: device
`), 0600))
	s := &Server{config: &core.ServerConfig{Filename: filename}}
	for _, tc := range []struct {
		members string
		status  int
	}{
		{`["lamp","sensor"]`, http.StatusBadRequest},
		{`["missing"]`, http.StatusBadRequest},
		{`["group"]`, http.StatusBadRequest},
		{`["lamp","lamp"]`, http.StatusBadRequest},
		{`invalid`, http.StatusBadRequest},
		{`["lamp","zigbee-lamp"]`, http.StatusOK},
		{`[]`, http.StatusOK},
		{`["sensor"]`, http.StatusOK},
	} {
		before, err := os.ReadFile(filename)
		require.NoError(t, err)
		form := url.Values{"name": {"group"}, "type": {"group"}, "members": {tc.members}}
		req := httptest.NewRequest(http.MethodPost, "/devices/edit/save", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res := httptest.NewRecorder()
		s.SaveDeviceEdits().ServeHTTP(res, req)
		require.Equal(t, tc.status, res.Code, res.Body.String())
		if tc.status != http.StatusOK {
			after, err := os.ReadFile(filename)
			require.NoError(t, err)
			require.Equal(t, before, after)
		} else {
			configured, err := core.LoadConfiguredDevices(filename)
			require.NoError(t, err)
			var expected []string
			require.NoError(t, json.Unmarshal([]byte(tc.members), &expected))
			require.Equal(t, expected, *configured[0].Options.Devices)
			require.True(t, *configured[0].Options.Hidden)
		}
	}
}

// Field edits must preserve metadata that the form does not expose and must not
// bring back deprecated fields after their replacement is removed.
func TestEditGenericDeviceFields(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "config.yaml")
	config := `devices:
  - name: station
    type: sensor
    options:
      sensors:
        - name: temperature
          history: true
          value_icons: {warm: hot}
          extension: keep
        - name: obsolete
      controls:
        - name: fan
          type: scale
          min: 10
  - name: legacy
    type: device
    options:
      fields: [humidity]
  - name: lamp
    type: light
`
	require.NoError(t, os.WriteFile(filename, []byte(config), 0600))
	s := &Server{config: &core.ServerConfig{Filename: filename}}

	page := httptest.NewRecorder()
	s.EditDevices("html").ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/devices/edit?name=station", nil))
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), `id="generic-field-template"`)
	require.Contains(t, page.Body.String(), `"Name":"temperature"`)
	require.Contains(t, page.Body.String(), `"Fields":["humidity"]`)

	save := func(name, deviceType string, fields *string) *httptest.ResponseRecorder {
		t.Helper()
		form := url.Values{"name": {name}, "type": {deviceType}}
		if fields != nil {
			form.Set("fields", *fields)
		}
		request := httptest.NewRequest(http.MethodPost, "/devices/edit/save", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		s.SaveDeviceEdits().ServeHTTP(response, request)
		return response
	}

	require.Equal(t, http.StatusOK, save("legacy", "device", nil).Code)
	devices, err := core.LoadConfiguredDevices(filename)
	require.NoError(t, err)
	require.Equal(t, []string{"humidity"}, *devices[1].Options.Fields)

	invalid := []struct{ name, deviceType, fields string }{
		{"station", "sensor", `null`},
		{"station", "sensor", `[{"name":" " }]`},
		{"station", "sensor", `[{"name":"fan","type":"bad"}]`},
		{"station", "sensor", `[{"name":"dup"},{"name":"dup"}]`},
		{"lamp", "light", `[]`},
	}
	before, err := os.ReadFile(filename)
	require.NoError(t, err)
	for _, tc := range invalid {
		response := save(tc.name, tc.deviceType, &tc.fields)
		require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	}
	after, err := os.ReadFile(filename)
	require.NoError(t, err)
	require.Equal(t, before, after)

	fields := `[
		{"name":"temperature","icon":"🌡️","hidden":true},
		{"name":"fan","type":"bool","icon":"fan.png","hidden":true},
		{"name":"brightness","type":"scale"},
		{"name":"pressure"}
	]`
	response := save("station", "sensor", &fields)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	devices, err = core.LoadConfiguredDevices(filename)
	require.NoError(t, err)
	options := devices[0].Options
	require.Len(t, *options.Sensors, 2)
	temperature := (*options.Sensors)[0]
	require.Equal(t, "temperature", temperature.Name)
	require.Equal(t, "🌡️", temperature.Icon)
	require.True(t, temperature.Hidden)
	require.True(t, *temperature.History)
	require.Equal(t, map[string]string{"warm": "hot"}, temperature.ValueIcons)
	require.Equal(t, "pressure", (*options.Sensors)[1].Name)
	require.Len(t, *options.Controls, 2)
	fan := (*options.Controls)[0]
	require.Equal(t, core.ControlTypeBool, fan.Type)
	require.Equal(t, "fan.png", fan.Icon)
	require.True(t, fan.Hidden)
	require.Equal(t, 10, *fan.Min)
	require.Equal(t, "brightness", (*options.Controls)[1].Name)
	contents, err := os.ReadFile(filename)
	require.NoError(t, err)
	require.Contains(t, string(contents), "extension: keep")

	empty := "[]"
	response = save("legacy", "device", &empty)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	devices, err = core.LoadConfiguredDevices(filename)
	require.NoError(t, err)
	require.Nil(t, devices[1].Options.Fields)
	require.Empty(t, *devices[1].Options.Sensors)
}

func TestDeleteConfiguredDevice(t *testing.T) {
	const name = "Bedroom lamp / 1"
	filename := filepath.Join(t.TempDir(), "dimmyd.conf.yaml")
	original := `# Keep this comment.
custom_setting: preserved
devices:
  - name: Bedroom lamp / 1
    type: light
    topic: zigbee/bedroom
  - name: other
    type: light
    topic: zigbee/other
  - name: group
    type: group
    options:
      devices: [Bedroom lamp / 1, other]
panels:
  - label: Lights
    devices: [Bedroom lamp / 1, other]
rules:
  - triggers:
      - device: Bedroom lamp / 1
        key: brightness
        condition: {operator: ">", value: 0}
      - device: other
        key: brightness
        condition: {operator: ">", value: 0}
    receivers:
      - device: other
        key: brightness
        value: "50"
`
	require.NoError(t, os.WriteFile(filename, []byte(original), 0o600))
	s := &Server{config: &core.ServerConfig{Filename: filename}}
	handler := newHTTPServer(":0", s.routes("html")).Handler
	send := func(method, path, device, origin string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(url.Values{"name": {device}, "rules": {"1"}}.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	editor := send(http.MethodGet, "/devices/edit", "", "")
	require.Equal(t, http.StatusOK, editor.Code)
	require.Contains(t, editor.Body.String(), `id="delete-device-btn"`)
	discovery := send(http.MethodGet, "/devices/new-devices", "", "")
	require.Equal(t, http.StatusOK, discovery.Code)
	require.NotContains(t, discovery.Body.String(), `id="delete-device-btn"`)

	const deletePath = "/devices/edit/delete"
	require.Equal(t, http.StatusMethodNotAllowed, send(http.MethodPut, deletePath, name, "").Code)
	require.Equal(t, http.StatusBadRequest, send(http.MethodPost, deletePath, "", "").Code)
	require.Equal(t, http.StatusNotFound, send(http.MethodPost, deletePath, "missing", "").Code)
	require.Equal(t, http.StatusForbidden, send(http.MethodPost, deletePath, name, "https://other.example").Code)
	before, err := os.ReadFile(filename)
	require.NoError(t, err)
	require.Equal(t, original, string(before))

	response := send(http.MethodPost, deletePath, name, "")
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
	require.Equal(t, http.StatusNotFound, send(http.MethodPost, deletePath, name, "").Code)

	saved, err := os.ReadFile(filename)
	require.NoError(t, err)
	require.Contains(t, string(saved), "# Keep this comment.")
	require.Contains(t, string(saved), "custom_setting: preserved")
	info, err := os.Stat(filename)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	var config core.ServerConfig
	require.NoError(t, yaml.Unmarshal(saved, &config))
	require.Len(t, config.Devices, 2)
	require.Equal(t, "other", config.Devices[0].Name)
	require.Equal(t, "group", config.Devices[1].Name)
	require.Equal(t, []string{"other"}, *config.Devices[1].Options.Devices)
	require.Equal(t, []string{"other"}, config.Panels[0].Devices)
	require.Empty(t, config.Rules)

	devices := send(http.MethodGet, "/devices?deleted=1", "", "")
	require.Equal(t, http.StatusOK, devices.Code)
	require.Contains(t, devices.Body.String(), "Device deleted.")
	require.NotContains(t, devices.Body.String(), name)

	s.initialize(&config)
	require.NotContains(t, s.devices, name)
	require.Empty(t, s.rules)
}

func TestDeviceDeletionRemovesSeparateAndScheduledRules(t *testing.T) {
	dir := t.TempDir()
	filename, rulesPath := filepath.Join(dir, "dimmyd.conf.yaml"), filepath.Join(dir, "rules.conf.yaml")
	configYAML := "devices: [{name: lamp, type: light}, {name: other, type: light}]\n"
	require.NoError(t, os.WriteFile(filename, []byte(configYAML), 0o600))
	rulesYAML := `# Keep this file comment.
- triggers: [{device: other, key: brightness, condition: {operator: ">", value: 0}}]
  receivers: [{device: lamp, key: brightness, value: "50"}]
# Keep this rule comment.
- triggers: [{device: other, key: brightness, condition: {operator: ">", value: 0}}]
  receivers: [{device: other, key: brightness, value: "40"}]
`
	require.NoError(t, os.WriteFile(rulesPath, []byte(rulesYAML), 0o600))

	config := core.ServerConfig{Filename: filename, RulesFilename: rulesPath}
	require.NoError(t, yaml.Unmarshal([]byte(configYAML), &config))
	require.NoError(t, yaml.Unmarshal([]byte(rulesYAML), &config.Rules))
	s := &Server{}
	s.initialize(&config)
	unaffected := s.rules[1]
	scheduled := dimmyDevices.NewRule(config.Rules[0], s.devices)
	scheduled.SingleUse = true
	s.rules = append(s.rules, scheduled)

	const endpoint = "/devices/edit/delete"
	send := func(method, url string, form url.Values) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, url, strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		s.DeleteDevice()(response, request)
		return response
	}

	preview := send(http.MethodGet, endpoint+"?name=lamp", nil)
	require.Equal(t, http.StatusOK, preview.Code)
	require.JSONEq(t, `{"rules":2}`, preview.Body.String())
	form := url.Values{"name": {"lamp"}, "rules": {"1"}}
	require.Equal(t, http.StatusConflict, send(http.MethodPost, endpoint, form).Code)
	unchanged, err := os.ReadFile(rulesPath)
	require.NoError(t, err)
	require.Equal(t, rulesYAML, string(unchanged))
	unchanged, err = os.ReadFile(filename)
	require.NoError(t, err)
	require.Equal(t, configYAML, string(unchanged))

	form.Set("rules", "2")
	deleted := send(http.MethodPost, endpoint, form)
	require.Equal(t, http.StatusNoContent, deleted.Code, deleted.Body.String())
	require.Equal(t, []*dimmyDevices.Rule{unaffected}, s.rules)
	require.Len(t, s.config.Rules, 1)
	s.devices["other"].SetCurrent(100)
	require.True(t, unaffected.CheckTriggers())

	remaining, err := os.ReadFile(rulesPath)
	require.NoError(t, err)
	require.Contains(t, string(remaining), "# Keep this rule comment.")
	require.NotContains(t, string(remaining), "device: lamp")
	var rules []core.RuleConfig
	require.NoError(t, yaml.Unmarshal(remaining, &rules))
	require.Equal(t, s.config.Rules, rules)
	info, err := os.Stat(rulesPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}
