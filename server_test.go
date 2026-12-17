package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PhilGruber/dimmy/core"
	dimmyDevices "github.com/PhilGruber/dimmy/devices"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestInitializeRoomDashboards(t *testing.T) {
	config := &core.ServerConfig{
		Devices: []core.DeviceConfig{
			{Name: "kitchen-light", Type: "device", Room: "Kitchen"},
			{Name: "kitchen-sensor", Type: "device", Room: "Kitchen"},
			{Name: "bedroom-light", Type: "device", Room: "Bedroom"},
			{Name: "unassigned", Type: "device"},
			{Name: "reserved-default", Type: "device", Room: "default"},
			{Name: "reserved-all", Type: "device", Room: "all"},
		},
		Panels: []core.PanelConfig{{Label: "Configured", Devices: []string{"kitchen-light"}}},
	}
	s := &Server{}
	s.initialize(config)

	require.Len(t, s.dashboards, 5)
	require.Len(t, s.dashboards["rooms"], 2)
	require.NotContains(t, s.dashboards, "")
	for room, names := range map[string][]string{
		"Kitchen": {"kitchen-light", "kitchen-sensor"},
		"Bedroom": {"bedroom-light"},
	} {
		require.Len(t, s.dashboards[room], 1)
		panel := s.dashboards[room][0]
		require.Equal(t, room, panel.GetLabel())
		var actual []string
		for _, device := range panel.GetDevices() {
			actual = append(actual, device.GetName())
		}
		require.ElementsMatch(t, names, actual)
	}
	for _, name := range []string{"default", "all"} {
		require.Len(t, s.dashboards[name], 6)
		require.Equal(t, "Configured", s.dashboards[name][0].GetLabel())
		for _, panel := range s.dashboards[name] {
			require.NotContains(t, []string{"Kitchen", "Bedroom"}, panel.GetLabel())
		}
	}
}

func TestSaveUnknownDevice(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "dimmyd.conf.yaml")
	require.NoError(t, os.WriteFile(filename, []byte("mqtt_server: localhost\ndevices: []\n"), 0o600))

	topic := "zigbee/kitchen-sensor"
	device := dimmyDevices.NewDeviceFromMessage(topic, map[string]any{
		"temperature": 21.5,
		"humidity":    48.0,
		"state":       "On",
	})
	device.UpdateFromMessage(map[string]any{"state": "oFF"})
	server := &Server{
		devices:        make(map[string]dimmyDevices.DeviceInterface),
		unknownDevices: map[string]dimmyDevices.DeviceInterface{topic: device},
		config:         &core.ServerConfig{Filename: filename},
	}

	form := url.Values{"topic": {topic}, "name": {"Kitchen Sensor"}, "type": {"generic-device"}, "room": {" Kitchen "}, "protocol": {"cbus"}}
	form.Set("label", "Kitchen climate")
	form.Set("icon", "🌡️")
	form.Set("min", "0")
	form.Set("max", "200")
	request := httptest.NewRequest(http.MethodPost, "/devices/save", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()

	server.SaveUnknownDevice().ServeHTTP(response, request)

	require.Equal(t, http.StatusCreated, response.Code)
	require.NotContains(t, server.unknownDevices, topic)
	require.NotNil(t, server.devices["Kitchen Sensor"])
	require.Equal(t, "Kitchen Sensor", server.devices["Kitchen Sensor"].GetName())
	require.Equal(t, "Kitchen climate", server.devices["Kitchen Sensor"].GetLabel())

	data, err := os.ReadFile(filename)
	require.NoError(t, err)
	var config core.ServerConfig
	require.NoError(t, yaml.Unmarshal(data, &config))
	require.Len(t, config.Devices, 1)
	require.Equal(t, "Kitchen climate", config.Devices[0].Label)
	require.Equal(t, "🌡️", config.Devices[0].Icon)
	require.Equal(t, 0, *config.Devices[0].Options.Min)
	require.Equal(t, 200, *config.Devices[0].Options.Max)
	require.Equal(t, "Kitchen Sensor", config.Devices[0].Name)
	require.Equal(t, "device", config.Devices[0].Type)
	require.Equal(t, topic, config.Devices[0].Topic)
	require.Equal(t, "cbus", config.Devices[0].Protocol)
	require.Equal(t, "Kitchen", config.Devices[0].Room)
	require.Equal(t, "Kitchen", server.devices["Kitchen Sensor"].GetRoom())
	require.Len(t, *config.Devices[0].Options.Sensors, 2)
	require.NotNil(t, config.Devices[0].Options.Controls)
	controls := *config.Devices[0].Options.Controls
	require.Len(t, controls, 1)
	require.Equal(t, "state", controls[0].Name)
	require.Equal(t, core.ControlTypeBool, controls[0].Type)
	require.Equal(t, []any{"On", "oFF"}, controls[0].Values)
}

func TestSaveUnknownDeviceInvalidTypeReleasesLock(t *testing.T) {
	for _, typ := range []string{"", "unsupported"} {
		t.Run(typ, func(t *testing.T) {
			topic := "zigbee/test"
			s := &Server{devices: make(map[string]dimmyDevices.DeviceInterface), unknownDevices: map[string]dimmyDevices.DeviceInterface{topic: dimmyDevices.NewDeviceFromMessage(topic, map[string]any{"temperature": 21.0})}}
			form := url.Values{"topic": {topic}, "name": {"test"}, "type": {typ}}
			req := httptest.NewRequest(http.MethodPost, "/devices/new-devices/save", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			res := httptest.NewRecorder()
			require.NotPanics(t, func() { s.SaveUnknownDevice().ServeHTTP(res, req) })
			require.Equal(t, http.StatusUnprocessableEntity, res.Code)
			require.True(t, s.mutex.TryLock(), "request left the server locked")
			s.mutex.Unlock()
			require.Empty(t, s.devices)
			require.Contains(t, s.unknownDevices, topic)
		})
	}
}

func TestReceiveRequestLimitsAndLogging(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)
	for _, tc := range []struct {
		name, body string
		status     int
		queued     bool
	}{
		{"valid", `{"device":"light","value":"private-value"}`, http.StatusOK, true},
		{"invalid", `private-value`, http.StatusBadRequest, false},
		{"oversized", strings.Repeat("x", maxRequestBodyBytes+1), http.StatusRequestEntityTooLarge, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{channel: make(chan core.SwitchRequest, 1)}
			req := httptest.NewRequest(http.MethodPost, "/api/switch", strings.NewReader(tc.body))
			req.ContentLength = -1 // Also protect chunked/unknown-length requests.
			res := httptest.NewRecorder()
			s.ReceiveRequest().ServeHTTP(res, req)
			require.Equal(t, tc.status, res.Code)
			require.Equal(t, tc.queued, len(s.channel) == 1)
		})
	}
	require.NotContains(t, logs.String(), "private-value")
	require.Empty(t, logs.String())
}

func TestHTTPServerLimitsBodies(t *testing.T) {
	var readErr error
	var size int
	srv := newHTTPServer(":0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		size, readErr = len(data), err
	}))
	srv.Handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
	var tooLarge *http.MaxBytesError
	require.ErrorAs(t, readErr, &tooLarge)
	require.Equal(t, maxRequestBodyBytes, size)
	require.Positive(t, srv.ReadHeaderTimeout)
	require.Positive(t, srv.ReadTimeout)
	require.Positive(t, srv.WriteTimeout)
	require.Positive(t, srv.IdleTimeout)
}

func TestDashboardCbusLightValue(t *testing.T) {
	name := "CBUS Light"
	light := dimmyDevices.NewLight(core.DeviceConfig{Name: name, Topic: "cbus/JERV/backyard/ceiling", Protocol: "cbus"})
	light.SetCurrent(50)
	server := &Server{
		devices:    map[string]dimmyDevices.DeviceInterface{name: light},
		dashboards: map[string][]dimmyDevices.Panel{"default": {dimmyDevices.NewPanelFromDevice(light)}},
	}
	response := httptest.NewRecorder()
	server.ShowDashboard("html")(response, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Body.String(), "id='value_"+name+"'>50%</span>")
	require.NotContains(t, response.Body.String(), "parseInt(")
	status := httptest.NewRecorder()
	server.ShowStatus(&server.devices)(status, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	var state map[string]struct {
		Brightness float64 `json:"brightness"`
	}
	require.NoError(t, json.Unmarshal(status.Body.Bytes(), &state))
	require.Equal(t, float64(50), state[name].Brightness)
}

func TestDashboardOmitsHiddenSensors(t *testing.T) {
	var config core.DeviceConfig
	require.NoError(t, yaml.Unmarshal([]byte(`name: climate
options:
  sensors:
    - name: temperature
    - name: humidity
      hidden: false
    - name: illuminance
      hidden: true
`), &config))
	device := dimmyDevices.NewDevice(config)
	s := &Server{dashboards: map[string][]dimmyDevices.Panel{"default": {dimmyDevices.NewPanelFromDevice(device)}}}
	res := httptest.NewRecorder()
	s.ShowDashboard("html")(res, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusOK, res.Code)
	body := res.Body.String()
	require.Contains(t, body, "history_link_climate_temperature")
	require.Contains(t, body, "history_link_climate_humidity")
	require.NotContains(t, body, "climate_illuminance")
	require.Contains(t, device.GetTriggers(), "illuminance")
}

func TestDashboardIRCommandsFollowConfigOrder(t *testing.T) {
	var config core.DeviceConfig
	require.NoError(t, yaml.Unmarshal([]byte(`name: remote
type: ircontrol
options:
  commands:
    power: IR_POWER
    cool: IR_COOL
    off: IR_OFF
`), &config))
	device := dimmyDevices.NewIrControl(config)
	s := &Server{dashboards: map[string][]dimmyDevices.Panel{"default": {dimmyDevices.NewPanelFromDevice(device)}}}
	res := httptest.NewRecorder()
	s.ShowDashboard("html")(res, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusOK, res.Code)
	body := res.Body.String()
	power, cool, off := strings.Index(body, `data-command="power"`), strings.Index(body, `data-command="cool"`), strings.Index(body, `data-command="off"`)
	require.NotEqual(t, -1, power)
	require.Greater(t, cool, power)
	require.Greater(t, off, cool)
}

func TestUnknownDevicesRoomOptions(t *testing.T) {
	s := &Server{
		devices: map[string]dimmyDevices.DeviceInterface{
			"one":   dimmyDevices.NewDevice(core.DeviceConfig{Name: "one", Room: "Kitchen"}),
			"two":   dimmyDevices.NewDevice(core.DeviceConfig{Name: "two", Room: "Kitchen"}),
			"three": dimmyDevices.NewDevice(core.DeviceConfig{Name: "three", Room: "Bedroom"}),
		},
	}
	res := httptest.NewRecorder()
	s.ShowUnknownDevices("html").ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/devices/new-devices", nil))
	require.Equal(t, http.StatusOK, res.Code)
	body := res.Body.String()
	require.Equal(t, 1, strings.Count(body, `<option value="Kitchen">`))
	require.Contains(t, body, `<option value="Bedroom">`)
	require.Less(t, strings.Index(body, `<option value="Bedroom">`), strings.Index(body, `<option value="Kitchen">`))
}

func TestClearMultipleFiredRules(t *testing.T) {
	first := &dimmyDevices.Rule{SingleUse: true}
	retained := &dimmyDevices.Rule{}
	last := &dimmyDevices.Rule{SingleUse: true}
	s := &Server{rules: []*dimmyDevices.Rule{first, retained, last}}
	require.NotPanics(t, func() { s.clearFiredRules([]int{0, 1, 2}) })
	require.Equal(t, []*dimmyDevices.Rule{retained}, s.rules)
}

func TestSaveRulesWithInvalidExistingControls(t *testing.T) {
	controls := []core.Control{{Name: "power"}}
	sensors := []core.Sensor{{Name: "temperature"}}
	device := dimmyDevices.NewDevice(core.DeviceConfig{Name: "sensor", Options: &core.ConfigOptions{Controls: &controls, Sensors: &sensors}})
	valid := core.RuleConfig{
		Triggers:  []core.TriggerConfig{{DeviceName: "sensor", Key: "temperature", Active: true, Condition: core.ReceiverConditionConfig{Operator: "==", Value: "20"}}},
		Receivers: []core.ReceiverConfig{{DeviceName: "sensor", Key: "power", Value: "on"}},
	}
	broken := valid
	broken.Receivers = []core.ReceiverConfig{{DeviceName: "sensor", Key: "removed", Value: "on"}}
	broken.Triggers = append([]core.TriggerConfig(nil), valid.Triggers...)
	broken.Triggers[0].Condition.Value = 20
	otherBroken := valid
	otherBroken.Receivers = []core.ReceiverConfig{{DeviceName: "missing-device", Key: "power", Value: "on"}}
	for _, tc := range []struct {
		name    string
		updated []core.RuleConfig
		status  int
	}{
		{"delete broken rule while another remains", []core.RuleConfig{otherBroken}, http.StatusOK},
		{"repair broken rule while another remains", []core.RuleConfig{valid, otherBroken}, http.StatusOK},
		{"delete all rules", []core.RuleConfig{}, http.StatusOK},
		{"reject newly introduced broken rule", []core.RuleConfig{broken, otherBroken, broken}, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filename := filepath.Join(t.TempDir(), "rules.yaml")
			original := []core.RuleConfig{broken, otherBroken}
			require.NoError(t, core.SaveRulesConfig(filename, original))
			s := &Server{devices: map[string]dimmyDevices.DeviceInterface{"sensor": device}, config: &core.ServerConfig{Rules: original, RulesFilename: filename}}
			body, err := json.Marshal(tc.updated)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPut, "/api/rules", bytes.NewReader(body))
			res := httptest.NewRecorder()
			s.SaveRules().ServeHTTP(res, req)
			require.Equal(t, tc.status, res.Code, res.Body.String())
			if tc.status == http.StatusOK {
				var persisted []core.RuleConfig
				data, err := os.ReadFile(filename)
				require.NoError(t, err)
				require.NoError(t, yaml.Unmarshal(data, &persisted))
				require.Equal(t, tc.updated, persisted)
			} else {
				require.Equal(t, original, s.config.Rules)
			}
		})
	}
}

func TestEditRulesShowsConfiguredMissingDevices(t *testing.T) {
	s := &Server{devices: map[string]dimmyDevices.DeviceInterface{}, config: &core.ServerConfig{Rules: []core.RuleConfig{
		{Receivers: []core.ReceiverConfig{{DeviceName: "missing-lamp", Key: "old-control", Value: "on"}}},
		{Receivers: []core.ReceiverConfig{{DeviceName: "second-missing-lamp", Key: "other-control", Value: "on"}}},
	}}}
	res := httptest.NewRecorder()
	s.EditRules("html").ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/rules", nil))
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), "missing-lamp (unavailable)")
	require.Contains(t, res.Body.String(), "old-control: on")
	require.Contains(t, res.Body.String(), `data-edit-rule="0"`)
	require.Contains(t, res.Body.String(), `data-delete-rule="1"`)
}

func TestEditRulesIncludesIRCommands(t *testing.T) {
	commands := core.Commands{{Name: "power", Value: "IR_POWER"}, {Name: "cool", Value: "IR_COOL"}}
	ir := dimmyDevices.NewIrControl(core.DeviceConfig{Name: "AC", Options: &core.ConfigOptions{Commands: &commands}})
	s := &Server{devices: map[string]dimmyDevices.DeviceInterface{"AC": ir}, config: &core.ServerConfig{}}
	res := httptest.NewRecorder()
	s.EditRules("html").ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/rules/edit", nil))
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), `"type":"IRControl"`)
	require.Contains(t, res.Body.String(), `"commands":["cool","power"]`)
	require.NotContains(t, res.Body.String(), "IR_POWER")
}

func TestRuleEditorShowsScriptDiscoveryDirectory(t *testing.T) {
	shell := dimmyDevices.NewShell(core.DeviceConfig{Name: "shell"})
	s := &Server{devices: map[string]dimmyDevices.DeviceInterface{"shell": shell}, config: &core.ServerConfig{}}
	res := httptest.NewRecorder()
	s.EditRules("html").ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/rules/edit", nil))
	require.Equal(t, http.StatusOK, res.Code)
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	directoryJSON, err := json.Marshal(filepath.Join(home, "scripts"))
	require.NoError(t, err)
	require.Contains(t, res.Body.String(), `"script_directory":`+string(directoryJSON))
}

func TestSaveRulesRejectsMultipleOnChangeTriggers(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "rules.yaml")
	require.NoError(t, os.WriteFile(filename, []byte("[]\n"), 0600))
	s := &Server{config: &core.ServerConfig{RulesFilename: filename}}
	body := `[{"triggers":[{"device":"light","key":"brightness","on_change":true},{"device":"temperature","key":"temperature","on_change":true}],"receivers":[]}]`
	res := httptest.NewRecorder()
	s.SaveRules().ServeHTTP(res, httptest.NewRequest(http.MethodPut, "/api/rules", strings.NewReader(body)))
	require.Equal(t, http.StatusBadRequest, res.Code)
	require.Contains(t, res.Body.String(), "only one trigger")
	data, err := os.ReadFile(filename)
	require.NoError(t, err)
	require.Equal(t, "[]\n", string(data))
}

func TestDeviceListBattery(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(filename, []byte("devices:\n  - name: sensor\n    type: device\n"), 0600))
	for _, tc := range []struct {
		name  string
		level *int
		text  string
		low   bool
	}{
		{"zero", core.ToPtr(0), "🪫 0%", true},
		{"low", core.ToPtr(19), "🪫 19%", true},
		{"threshold", core.ToPtr(20), "20%", false},
		{"full", core.ToPtr(100), "100%", false},
		{"unknown", nil, "—", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			device := dimmyDevices.NewDevice(core.DeviceConfig{Name: "sensor"})
			device.Battery = tc.level
			s := &Server{config: &core.ServerConfig{Filename: filename}, devices: map[string]dimmyDevices.DeviceInterface{"sensor": device}}
			res := httptest.NewRecorder()
			s.EditDevices("html").ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/devices", nil))
			require.Equal(t, http.StatusOK, res.Code)
			require.Contains(t, res.Body.String(), "<td>"+tc.text+"</td>")
			if !tc.low {
				require.NotContains(t, res.Body.String(), "🪫")
			}
		})
	}
}

func TestEditRulesRendersIconFiles(t *testing.T) {
	webroot := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(webroot, "assets", "icons"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(webroot, "assets", "icons", "ac.png"), []byte("image"), 0644))
	tmpl, err := os.ReadFile("html/rules.html")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(webroot, "rules.html"), tmpl, 0644))
	for _, icon := range []string{"ac.png", "missing.png", "💡"} {
		t.Run(icon, func(t *testing.T) {
			device := dimmyDevices.NewDevice(core.DeviceConfig{Name: "remote", Icon: icon})
			s := &Server{devices: map[string]dimmyDevices.DeviceInterface{"remote": device}, config: &core.ServerConfig{Rules: []core.RuleConfig{{
				Triggers:  []core.TriggerConfig{{DeviceName: "remote", Key: "command"}},
				Receivers: []core.ReceiverConfig{{DeviceName: "remote", Key: "command"}},
			}}}}
			res := httptest.NewRecorder()
			s.EditRules(webroot).ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/rules/edit", nil))
			require.Equal(t, http.StatusOK, res.Code)
			if icon == "ac.png" {
				require.Equal(t, 2, strings.Count(res.Body.String(), `<img class="icon" src="/assets/icons/ac.png" alt="">`))
				require.Contains(t, res.Body.String(), `"icon_url":"/assets/icons/ac.png"`)
			} else {
				require.Contains(t, res.Body.String(), icon+" remote</span>")
				require.NotContains(t, res.Body.String(), `"icon_url"`)
			}
		})
	}
}

func TestEditRulesRefreshesChangedAssets(t *testing.T) {
	webroot := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(webroot, "assets"), 0755))
	tmpl, err := os.ReadFile("html/rules.html")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(webroot, "rules.html"), tmpl, 0644))
	s := &Server{config: &core.ServerConfig{}}
	previous := ""
	for _, asset := range []string{"rules.js", "rules.css"} {
		require.NoError(t, os.WriteFile(filepath.Join(webroot, "assets", asset), []byte("updated"), 0644))
		res := httptest.NewRecorder()
		s.EditRules(webroot).ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/rules/edit", nil))
		require.Equal(t, http.StatusOK, res.Code)
		require.Contains(t, res.Body.String(), "/assets/rules.js?v=")
		require.Contains(t, res.Body.String(), "/assets/rules.css?v=")
		require.NotEqual(t, previous, res.Body.String())
		previous = res.Body.String()
	}
}

func TestRulesGroupedByRoom(t *testing.T) {
	devices := map[string]dimmyDevices.DeviceInterface{
		"kitchen": dimmyDevices.NewDevice(core.DeviceConfig{Name: "kitchen", Room: "Kitchen"}),
		"bedroom": dimmyDevices.NewDevice(core.DeviceConfig{Name: "bedroom", Room: "Bedroom"}),
		"general": dimmyDevices.NewDevice(core.DeviceConfig{Name: "general"}),
	}
	rules := []core.RuleConfig{
		{Triggers: []core.TriggerConfig{{DeviceName: "general"}}, Receivers: []core.ReceiverConfig{{DeviceName: "kitchen"}}},
		{Triggers: []core.TriggerConfig{{DeviceName: "kitchen"}}, Receivers: []core.ReceiverConfig{{DeviceName: "bedroom"}}},
		{Triggers: []core.TriggerConfig{{DeviceName: "missing"}}, Receivers: []core.ReceiverConfig{{DeviceName: "general"}}},
		{Triggers: []core.TriggerConfig{{DeviceName: "bedroom"}}, Receivers: []core.ReceiverConfig{{DeviceName: "bedroom"}}},
	}
	groups := groupRulesByRoom(rules, devices)
	require.Len(t, groups, 4)
	for i, expected := range []struct {
		room  string
		index int
	}{{"Bedroom", 3}, {"General", 2}, {"Kitchen", 0}, {"Multiple Rooms", 1}} {
		require.Equal(t, expected.room, groups[i].Room)
		require.Len(t, groups[i].Rules, 1)
		require.Equal(t, expected.index, groups[i].Rules[0].Index)
	}
	s := &Server{devices: devices, config: &core.ServerConfig{Rules: rules}}
	res := httptest.NewRecorder()
	s.EditRules("html").ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/rules/edit", nil))
	require.Equal(t, http.StatusOK, res.Code)
	body := res.Body.String()
	for _, room := range []string{"Bedroom", "General", "Kitchen", "Multiple Rooms"} {
		require.Contains(t, body, `scope="rowgroup">`+room+`</th>`)
	}
	require.Less(t, strings.Index(body, `data-edit-rule="3"`), strings.Index(body, `data-edit-rule="0"`))
}

// Embedded interfaces make unexpected MQTT operations fail the test.
type subscriptionClient struct {
	mqtt.Client
	handlers      map[string]mqtt.MessageHandler
	subscriptions []string
}

func (c *subscriptionClient) Subscribe(topic string, qos byte, handler mqtt.MessageHandler) mqtt.Token {
	c.handlers[topic] = handler
	c.subscriptions = append(c.subscriptions, topic)
	return subscriptionToken{}
}

type subscriptionToken struct{}

func (subscriptionToken) Wait() bool                     { return true }
func (subscriptionToken) WaitTimeout(time.Duration) bool { return true }
func (subscriptionToken) Error() error                   { return nil }
func (subscriptionToken) Done() <-chan struct{} {
	done := make(chan struct{})
	close(done)
	return done
}

type subscribedDevice struct {
	dimmyDevices.DeviceInterface
	messages int
	polls    int
}

func (d *subscribedDevice) GetMessageHandler(chan core.SwitchRequest, dimmyDevices.DeviceInterface) mqtt.MessageHandler {
	return func(mqtt.Client, mqtt.Message) { d.messages++ }
}
func (d *subscribedDevice) PollValue(mqtt.Client) { d.polls++ }

func TestMqttReconnectRestoresSubscriptions(t *testing.T) {
	first := &subscribedDevice{DeviceInterface: dimmyDevices.NewLight(core.DeviceConfig{Name: "first", Topic: "cmnd/shared", Protocol: "tasmota"})}
	second := &subscribedDevice{DeviceInterface: dimmyDevices.NewLight(core.DeviceConfig{Name: "second", Topic: "cmnd/shared", Protocol: "tasmota"})}
	members := []string{"first"}
	all := map[string]dimmyDevices.DeviceInterface{"first": first, "second": second}
	all["group"] = dimmyDevices.NewGroup(core.DeviceConfig{Name: "group", Options: &core.ConfigOptions{Devices: &members}}, all)
	s := &Server{devices: all, config: &core.ServerConfig{}}
	opts := s.mqttOptions("localhost", "test")
	require.NotNil(t, opts.OnConnect)
	require.NotNil(t, opts.OnConnectionLost)
	require.NotNil(t, opts.OnReconnecting)
	c := &subscriptionClient{handlers: make(map[string]mqtt.MessageHandler)}
	opts.OnConnect(c)
	require.ElementsMatch(t, []string{"#", "tele/shared/STATE"}, c.subscriptions)
	c.handlers["tele/shared/STATE"](c, nil)
	require.Equal(t, 1, first.messages)
	require.Equal(t, 1, second.messages)
	// Simulate a clean broker session after reconnect, including a saved device.
	third := &subscribedDevice{DeviceInterface: dimmyDevices.NewLight(core.DeviceConfig{Name: "third", Topic: "cmnd/new", Protocol: "tasmota"})}
	s.devices["third"] = third
	c.handlers = make(map[string]mqtt.MessageHandler)
	c.subscriptions = nil
	opts.OnConnect(c)
	require.ElementsMatch(t, []string{"#", "tele/shared/STATE", "tele/new/STATE"}, c.subscriptions)
	c.handlers["tele/shared/STATE"](c, nil)
	c.handlers["tele/new/STATE"](c, nil)
	require.Equal(t, 2, first.messages)
	require.Equal(t, 2, second.messages)
	require.Equal(t, 1, third.messages)
	require.Equal(t, 2, first.polls)
	require.Equal(t, 1, third.polls)
}

func TestMqttTLSOptions(t *testing.T) {
	for _, tc := range []struct {
		name, yaml, broker string
		tls                bool
	}{
		{"default", "mqtt_server: broker.example", "tcp://broker.example:1883", false},
		{"TLS", "mqtt_server: broker.example\nmqtt_tls: true", "tls://broker.example:8883", true},
		{"TLS custom port", "mqtt_server: broker.example\nmqtt_tls: true\nmqtt_port: 28883", "tls://broker.example:28883", true},
		{"TCP custom port", "mqtt_server: broker.example\nmqtt_port: 21883", "tcp://broker.example:21883", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var config core.ServerConfig
			require.NoError(t, yaml.Unmarshal([]byte(tc.yaml), &config))
			server := &Server{config: &config}
			options := server.mqttOptions(config.MqttServer, "test")
			require.Len(t, options.Servers, 1)
			require.Equal(t, tc.broker, options.Servers[0].String())
			if tc.tls {
				require.NotNil(t, options.TLSConfig)
				require.Equal(t, "broker.example", options.TLSConfig.ServerName)
				require.Equal(t, uint16(tls.VersionTLS12), options.TLSConfig.MinVersion)
				require.False(t, options.TLSConfig.InsecureSkipVerify)
			} else {
				require.Nil(t, options.TLSConfig)
			}
		})
	}
}

func TestDashboardGenericScaleControl(t *testing.T) {
	const name = "Schlafzimmer-Rollo"
	const topic = "zigbee/bedroom/blinds"
	var config core.DeviceConfig
	require.NoError(t, yaml.Unmarshal([]byte(`type: device
topic: zigbee/bedroom/blinds
name: Schlafzimmer-Rollo
options:
  sensors:
  controls:
    - name: position
      type: scale
    - name: tilt
      type: scale
      min: 5
      max: 80
`), &config))
	device := dimmyDevices.NewDevice(config)
	server := &Server{
		devices:    map[string]dimmyDevices.DeviceInterface{name: device},
		dashboards: map[string][]dimmyDevices.Panel{"default": {dimmyDevices.NewPanelFromDevice(device)}},
		channel:    make(chan core.SwitchRequest, 1),
	}

	device.GetMessageHandler(nil, device)(nil, dashboardPositionReport{})
	page := httptest.NewRecorder()
	server.ShowDashboard("html")(page, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), `data-device="Schlafzimmer-Rollo" data-control="position"`)
	require.Contains(t, page.Body.String(), `data-min="0" data-max="100"`)
	require.Contains(t, page.Body.String(), `data-min="5" data-max="80"`)
	require.Contains(t, page.Body.String(), `class="value left scale-value">--</span>`)

	status := httptest.NewRecorder()
	server.ShowStatus(&server.devices)(status, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	var readings map[string]struct{ Controls []core.Control }
	require.NoError(t, json.Unmarshal(status.Body.Bytes(), &readings))
	require.Equal(t, float64(42), readings[name].Controls[0].Value)

	request := httptest.NewRequest(http.MethodPost, "/api/switch", strings.NewReader(`{"device":"Schlafzimmer-Rollo","key":"position","value":"52","duration":1}`))
	response := httptest.NewRecorder()
	server.ReceiveRequest()(response, request)
	require.Equal(t, http.StatusOK, response.Code)
	command := <-server.channel
	require.Equal(t, name, command.Device)
	device.ProcessRequest(command)
	broker := &dashboardScaleBroker{}
	device.PublishValue(broker)
	require.Equal(t, topic+"/set", broker.topic)
	require.JSONEq(t, `{"position":52}`, broker.payload)
}

type dashboardPositionReport struct{ mqtt.Message }

func (dashboardPositionReport) Payload() []byte { return []byte(`{"position":42}`) }

type dashboardScaleBroker struct {
	mqtt.Client
	topic, payload string
}

func (b *dashboardScaleBroker) Publish(topic string, _ byte, _ bool, payload any) mqtt.Token {
	b.topic = topic
	b.payload = string(payload.([]byte))
	return subscriptionToken{}
}

func TestSaveDiscoveredLightsByProtocol(t *testing.T) {
	for _, tc := range []struct {
		protocol, topic string
		report          map[string]any
	}{
		{"zigbee", "zigbee/lamp", map[string]any{"brightness": float64(127), "state": "ON"}},
		{"tasmota", "cmnd/lamp", map[string]any{"Dimmer": float64(50), "POWER": "ON"}},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			filename := filepath.Join(t.TempDir(), "dimmyd.conf.yaml")
			require.NoError(t, os.WriteFile(filename, []byte("devices: []\n"), 0o600))
			discovered := dimmyDevices.NewDeviceFromMessage(tc.topic, tc.report)
			server := &Server{
				devices:        make(map[string]dimmyDevices.DeviceInterface),
				unknownDevices: map[string]dimmyDevices.DeviceInterface{tc.topic: discovered},
				config:         &core.ServerConfig{Filename: filename},
			}
			page := httptest.NewRecorder()
			server.ShowUnknownDevices("html")(page, httptest.NewRequest(http.MethodGet, "/devices/new-devices", nil))
			require.Equal(t, http.StatusOK, page.Code)
			require.Contains(t, page.Body.String(), `data-protocol="`+tc.protocol+`" data-type="light"`)
			require.NotContains(t, page.Body.String(), `value="zlight"`)

			form := url.Values{"name": {"lamp"}, "topic": {tc.topic}, "type": {"light"}, "protocol": {tc.protocol}}
			request := httptest.NewRequest(http.MethodPost, "/devices/new-devices/save", strings.NewReader(form.Encode()))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			response := httptest.NewRecorder()
			server.SaveUnknownDevice()(response, request)
			require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
			require.IsType(t, &dimmyDevices.Light{}, server.devices["lamp"])

			configs, err := core.LoadConfiguredDevices(filename)
			require.NoError(t, err)
			require.Len(t, configs, 1)
			require.Equal(t, "light", configs[0].Type)
			require.Equal(t, tc.protocol, configs[0].Protocol)
		})
	}
}
