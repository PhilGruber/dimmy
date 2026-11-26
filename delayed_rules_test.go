package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PhilGruber/dimmy/core"
	dimmyDevices "github.com/PhilGruber/dimmy/devices"
	"github.com/stretchr/testify/require"
)

func TestDelayedControlsUseSingleUseRule(t *testing.T) {
	source := dimmyDevices.NewLight(core.DeviceConfig{Name: "button"})
	lamp := dimmyDevices.NewLight(core.DeviceConfig{Name: "lamp"})
	other := dimmyDevices.NewLight(core.DeviceConfig{Name: "other"})
	clock := dimmyDevices.NewDimmyTime(core.DeviceConfig{Name: "time"}, 0, 0)
	s := &Server{devices: map[string]dimmyDevices.DeviceInterface{"button": source, "lamp": lamp, "other": other, "time": clock}, channel: make(chan core.SwitchRequest, 10)}
	rule := dimmyDevices.NewRule(core.RuleConfig{
		Triggers: []core.TriggerConfig{{DeviceName: "button", Key: "brightness", OnChange: true, Condition: core.ReceiverConditionConfig{Operator: "==", Value: "100"}}},
		Receivers: []core.ReceiverConfig{
			{DeviceName: "lamp", Key: "brightness", Value: "100"},
			{DeviceName: "lamp", Key: "brightness", Value: "0", Delay: 600},
			{DeviceName: "lamp", Key: "duration", Value: "2", Delay: 600},
			{DeviceName: "other", Key: "brightness", Value: "0", Delay: 600},
			{DeviceName: "other", Key: "brightness", Value: "100", Delay: 1200},
		},
	}, s.devices)
	s.rules = []*dimmyDevices.Rule{rule}
	source.SetCurrent(100)
	now := time.Now().Truncate(time.Second)
	s.processRules(now)
	require.Len(t, s.channel, 1)
	request := <-s.channel
	require.Equal(t, "lamp", request.Device)
	require.Equal(t, "100", request.Value)
	require.Len(t, s.rules, 3)
	require.True(t, s.rules[1].SingleUse)
	require.True(t, s.rules[2].SingleUse)
	require.Equal(t, 4, len(s.rules[1].Receivers)+len(s.rules[2].Receivers))
	s.processRules(now.Add(time.Second))
	require.Empty(t, s.channel)
	require.Len(t, s.rules, 3)
	// Advance the time-device trigger values to the scheduled deadline.
	for _, trigger := range clock.CreateTriggersFromTime(now.Add(10 * time.Minute)) {
		clock.UpdateRules(trigger.Key, trigger.Condition.Value)
	}
	s.processRules(now.Add(10 * time.Minute))
	require.Len(t, s.channel, 2)
	requests := make(map[string]core.SwitchRequest)
	for len(s.channel) > 0 {
		request := <-s.channel
		requests[request.Device] = request
	}
	require.Equal(t, "0", requests["lamp"].Value)
	require.Equal(t, 2, requests["lamp"].Duration)
	require.Equal(t, "0", requests["other"].Value)
	require.Len(t, s.rules, 2, "only the fired scheduled rule is removed")
	s.processRules(now.Add(10*time.Minute + time.Second))
	require.Empty(t, s.channel)
	for _, trigger := range clock.CreateTriggersFromTime(now.Add(20 * time.Minute)) {
		clock.UpdateRules(trigger.Key, trigger.Condition.Value)
	}
	s.processRules(now.Add(20 * time.Minute))
	require.Len(t, s.channel, 1)
	request = <-s.channel
	require.Equal(t, "other", request.Device)
	require.Equal(t, "100", request.Value)
	require.Len(t, s.rules, 1)
}

func TestSaveRulesKeepsScheduledControls(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "rules.yaml")
	require.NoError(t, os.WriteFile(filename, []byte("[]\n"), 0600))
	scheduled := &dimmyDevices.Rule{SingleUse: true}
	s := &Server{rules: []*dimmyDevices.Rule{scheduled}, config: &core.ServerConfig{RulesFilename: filename}}
	response := httptest.NewRecorder()
	s.SaveRules().ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/api/rules", strings.NewReader("[]")))
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, []*dimmyDevices.Rule{scheduled}, s.rules)
}

func TestRuleEditorShowsSingleUseRulesInTimeOrder(t *testing.T) {
	lamp := dimmyDevices.NewLight(core.DeviceConfig{Name: "lamp", Label: "Living room light"})
	clock := dimmyDevices.NewDimmyTime(core.DeviceConfig{Name: "time"}, 0, 0)
	s := &Server{devices: map[string]dimmyDevices.DeviceInterface{"lamp": lamp, "time": clock}, config: &core.ServerConfig{}}
	first := time.Now().Add(10 * time.Minute).Truncate(time.Second)
	last := first.Add(10 * time.Minute)
	makeScheduled := func(at time.Time, value string) *dimmyDevices.Rule {
		rule := dimmyDevices.NewRule(core.RuleConfig{
			Triggers:  clock.CreateTriggersFromTime(at),
			Receivers: []core.ReceiverConfig{{DeviceName: "lamp", Key: "brightness", Value: value}, {DeviceName: "lamp", Key: "duration", Value: "2"}},
		}, s.devices)
		rule.SingleUse = true
		return rule
	}
	s.rules = []*dimmyDevices.Rule{{}, makeScheduled(last, "100"), makeScheduled(first, "0")}
	views := s.activeSingleUseRules()
	require.Len(t, views, 2)
	require.True(t, first.Equal(views[0].FiringTime))
	require.True(t, last.Equal(views[1].FiringTime))
	res := httptest.NewRecorder()
	s.EditRules("html").ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/rules/edit", nil))
	require.Equal(t, http.StatusOK, res.Code)
	body := res.Body.String()
	require.Contains(t, body, "Active single-use rules")
	require.Contains(t, body, "Living room light")
	require.Contains(t, body, "brightness: 0")
	require.Contains(t, body, "duration: 2")
	require.Contains(t, body, `data-delete-single-use="`+s.rules[2].ID+`"`)
	firstPosition := strings.Index(body, first.Format("2006-01-02 15:04:05 MST"))
	lastPosition := strings.Index(body, last.Format("2006-01-02 15:04:05 MST"))
	require.NotEqual(t, -1, firstPosition)
	require.Greater(t, lastPosition, firstPosition)
	s.clearFiredRules([]int{2})
	require.Len(t, s.activeSingleUseRules(), 1)
	s.clearFiredRules([]int{1})
	res = httptest.NewRecorder()
	s.EditRules("html").ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/rules/edit", nil))
	require.Contains(t, res.Body.String(), "No active single-use rules.")
}

func TestDeleteSingleUseRule(t *testing.T) {
	lamp := dimmyDevices.NewLight(core.DeviceConfig{Name: "lamp"})
	s := &Server{devices: map[string]dimmyDevices.DeviceInterface{"lamp": lamp}, channel: make(chan core.SwitchRequest, 10)}
	makeRule := func(value string, singleUse bool) *dimmyDevices.Rule {
		rule := dimmyDevices.NewRule(core.RuleConfig{
			Triggers:  []core.TriggerConfig{{DeviceName: "lamp", Key: "brightness", Condition: core.ReceiverConditionConfig{Operator: "==", Value: "100"}}},
			Receivers: []core.ReceiverConfig{{DeviceName: "lamp", Key: "brightness", Value: value}},
		}, s.devices)
		rule.SingleUse = singleUse
		return rule
	}
	regular, removed, remaining := makeRule("0", false), makeRule("10", true), makeRule("50", true)
	s.rules = []*dimmyDevices.Rule{regular, removed, remaining}
	mux := http.NewServeMux()
	mux.Handle("/api/rules/single-use/{id}", s.DeleteSingleUseRule())
	for _, tc := range []struct {
		method, id string
		status     int
	}{
		{http.MethodGet, removed.ID, http.StatusMethodNotAllowed},
		{http.MethodDelete, regular.ID, http.StatusNotFound},
		{http.MethodDelete, removed.ID, http.StatusNoContent},
		{http.MethodDelete, removed.ID, http.StatusNotFound},
	} {
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, httptest.NewRequest(tc.method, "/api/rules/single-use/"+tc.id, nil))
		require.Equal(t, tc.status, res.Code, res.Body.String())
	}
	require.Equal(t, []*dimmyDevices.Rule{regular, remaining}, s.rules)
	lamp.SetCurrent(100)
	require.Nil(t, removed.Triggers[0].Condition.LastValue, "deleted rule is detached from device updates")
	s.processRules(time.Now())
	require.Len(t, s.channel, 2)
	for len(s.channel) > 0 {
		request := <-s.channel
		require.NotEqual(t, "10", request.Value, "deleted action cannot execute")
	}
}
