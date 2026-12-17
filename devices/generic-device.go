package devices

import (
	"fmt"
	"log"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/PhilGruber/dimmy/core"
	"github.com/PhilGruber/dimmy/transform"
	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type SensorValue struct {
	Value       any             `json:"value"`
	LastChanged time.Time       `json:"LastChanged"`
	Since       *time.Time      `json:"Since"`
	History     []SensorHistory `json:"History"`
}

type SensorHistory struct {
	Time  time.Time `json:"Time"`
	Value any       `json:"Value"`
}

type GenericDevice struct {
	Device

	Sensors          []core.Sensor           `json:"Sensors"`
	Controls         []core.Control          `json:"Controls"`
	Values           map[string]*SensorValue `json:"Values"`
	hasHistory       bool
	historyDB        core.SensorHistoryStore
	commandDuration  int
	valueMutex       *sync.RWMutex
	boolObservations map[string]boolControlObservation
}

func NewDevice(config core.DeviceConfig, historyDB ...core.SensorHistoryStore) *GenericDevice {
	s := GenericDevice{}
	if len(historyDB) > 0 {
		s.historyDB = historyDB[0]
	}
	s.setBaseConfig(config)
	s.MqttState = config.Topic

	s.Type = "sensor"

	s.hasHistory = false
	if config.Options != nil {

		if config.Options.Controls != nil && len(*config.Options.Controls) > 0 {
			s.Controls = make([]core.Control, len(*config.Options.Controls))
			for i, controlConfig := range *config.Options.Controls {
				s.Controls[i] = controlConfig
				s.Triggers = append(s.Triggers, controlConfig.Name)
				s.Receivers = append(s.Receivers, controlConfig.Name)
			}
		}

		if config.Options.Sensors != nil && len(*config.Options.Sensors) > 0 {
			s.Sensors = make([]core.Sensor, len(*config.Options.Sensors))
			for i, sensorConfig := range *config.Options.Sensors {
				s.Sensors[i] = sensorConfig
				s.Triggers = append(s.Triggers, sensorConfig.Name)
				if sensorConfig.Name == "temperature" {
					s.persistentFields = append(s.persistentFields, sensorConfig.Name)
				}
				if sensorConfig.Name == "temperature" || sensorConfig.Name == "humidity" || sensorConfig.Name == "illuminance" {
					s.hasHistory = true
				}
			}
		} else {
			// deprecated
			if config.Options.Fields != nil {
				for _, field := range *config.Options.Fields {
					s.Sensors = append(s.Sensors, core.Sensor{Name: field, Hidden: false})
					s.Triggers = append(s.Triggers, field)
				}
			}
		}

		if config.Options.History != nil {
			s.hasHistory = *config.Options.History
		}
	}

	for i := range s.Sensors {
		if s.Sensors[i].Icon == "" {
			s.Sensors[i].Icon = getIcon(s.Sensors[i].Name)
		}
	}

	for i := range s.Controls {
		if s.Controls[i].Icon == "" {
			s.Controls[i].Icon = getIcon(s.Controls[i].Name)
		}
	}

	if s.Icon == "" && len(s.Sensors) > 0 {
		s.Icon = s.Sensors[0].Icon
	}

	s.valueMutex = new(sync.RWMutex)

	s.Values = make(map[string]*SensorValue)
	for _, sensor := range s.Sensors {
		s.Values[sensor.Name] = &SensorValue{Value: nil, LastChanged: time.Unix(0, 0), History: make([]SensorHistory, 0)}
	}
	s.restoreHistory()

	return &s
}

func (d *GenericDevice) restoreHistory() {
	reader, ok := d.historyDB.(interface {
		RecentSensorHistory(string, string, int) ([]core.SensorReading, error)
	})
	if !ok || !d.hasHistory {
		return
	}
	for _, sensor := range d.Sensors {
		readings, err := reader.RecentSensorHistory(d.Name, sensor.Name, 10)
		if err != nil {
			log.Printf("[%32s] Could not restore %s history: %v", d.Name, sensor.Name, err)
			continue
		}
		if len(readings) == 0 {
			continue
		}
		value := d.Values[sensor.Name]
		for _, reading := range readings {
			value.History = append(value.History, SensorHistory{Time: reading.Time, Value: reading.Value})
		}
		latest := readings[len(readings)-1]
		value.Value, value.LastChanged = latest.Value, latest.Time
	}
}

func (d *GenericDevice) AddRule(rule *Rule) {
	d.Device.AddRule(rule)
	d.valueMutex.RLock()
	defer d.valueMutex.RUnlock()
	for i := range rule.Triggers {
		trigger := &rule.Triggers[i]
		if trigger.Device.GetName() != d.Name || !d.IsPersistent(trigger.Key) {
			continue
		}
		if reading := d.Values[trigger.Key]; reading != nil && reading.Value != nil {
			trigger.update(reading.Value, reading.LastChanged)
		}
	}
}

func NewDeviceFromMessage(topic string, data map[string]any) *GenericDevice {
	d := GenericDevice{}
	protocol := LikelyProtocol(topic, data)
	d.setBaseConfig(core.DeviceConfig{Name: topic, Topic: topic, Protocol: protocol})
	d.MqttState = topic
	d.Type = LikelyDeviceType(topic, data)
	d.valueMutex = new(sync.RWMutex)
	d.Values = make(map[string]*SensorValue)
	d.Hidden = false

	d.UpdateFromMessage(data)

	log.Printf("Found a new device of type %s at %s\n", d.Type, topic)

	return &d
}

func (d *GenericDevice) UpdateFromMessage(data map[string]any) {

	d.Type = LikelyDeviceType("", data)

	for key, value := range data {
		if d.likelySensor(key) && !d.hasSensor(key) {
			sensor := core.Sensor{
				Name:   key,
				Icon:   getIcon(key),
				Hidden: false,
			}
			if val, ok := value.(string); ok {
				sensor.Values = make([]string, 1)
				sensor.Values[0] = val
			}
			d.Sensors = append(d.Sensors, sensor)
			d.Triggers = append(d.Triggers, key)
			d.Values[key] = &SensorValue{LastChanged: time.Unix(0, 0), History: make([]SensorHistory, 0)}
		}
		d.discoverControl(key, value)
	}
}

func (d *GenericDevice) discoverControl(key string, value any) {
	values := d.observeBoolControl(key, value)
	index := d.controlIndex(key)
	if values == nil && !d.likelyControl(key) {
		if index >= 0 {
			d.Controls = slices.Delete(d.Controls, index, index+1)
			d.Receivers = removeField(d.Receivers, key)
			if !d.hasSensor(key) {
				d.Triggers = removeField(d.Triggers, key)
			}
		}
		return
	}
	if index < 0 {
		index = len(d.Controls)
		d.Controls = append(d.Controls, core.Control{Name: key, Icon: getIcon(key), Type: core.ControlTypeBool})
		if !d.hasSensor(key) {
			d.Triggers = append(d.Triggers, key)
		}
		d.Receivers = append(d.Receivers, key)
	}

	control := &d.Controls[index]
	if values != nil {
		control.Type = core.ControlTypeBool
		control.Min, control.Max = nil, nil
		control.Values = values
		return
	}
	control.Values = nil
	if key == "brightness" && control.Type != core.ControlTypeScale {
		control.Type = core.ControlTypeScale
		control.Min, control.Max = core.ToPtr(0), core.ToPtr(254)
	}
}

func removeField(fields []string, key string) []string {
	return slices.DeleteFunc(fields, func(field string) bool { return field == key })
}

func (d *GenericDevice) hasSensor(name string) bool {
	for _, sensor := range d.Sensors {
		if sensor.Name == name {
			return true
		}
	}
	return false
}

func (d *GenericDevice) controlIndex(name string) int {
	return slices.IndexFunc(d.Controls, func(control core.Control) bool { return control.Name == name })
}

func (d *GenericDevice) HasSensors() bool {
	return len(d.Sensors) > 0
}

func (d *GenericDevice) GetSensors() []core.Sensor {
	return d.Sensors
}

func (d *GenericDevice) HasControls() bool {
	return len(d.Controls) > 0
}

func (d *GenericDevice) GetControls() []core.Control {
	return d.Controls
}

func (d *GenericDevice) setControlValue(key string, value any, send bool) {

	for idx, control := range d.Controls {
		if control.Name == key {
			if control.Type == core.ControlTypeBool {
				value = valueForBoolControl(control, value, send)
			}
			d.Controls[idx].Value = value
			d.Controls[idx].NeedsSending = send
			//			log.Printf("[%32s] Setting control %s to %v (send=%v)\n", d.Name, key, value, send)
			d.UpdateRules(key, value)
			return
		}
	}
	log.Printf("[%32s] Warning: Control %s not found\n", d.Name, key)
}

func (d *GenericDevice) getControlValue(key string) any {
	for _, control := range d.Controls {
		if control.Name == key {
			return control.Value
		}
	}
	log.Printf("[%32s] Warning: Control %s not found\n", d.Name, key)
	return nil
}

func (d *GenericDevice) setSensorValue(key string, value any) {
	d.valueMutex.Lock()
	d.Values[key].Value = value
	d.Values[key].LastChanged = time.Now()

	for _, sensor := range d.Sensors {
		if sensor.ShowSince != nil && sensor.Name == key {
			if fmt.Sprintf("%v", value) == fmt.Sprintf("%v", *sensor.ShowSince) {
				now := time.Now()
				d.Values[key].Since = &now
			}
		}
	}

	d.valueMutex.Unlock()
	d.UpdateRules(key, value)

	if d.hasHistory {
		d.AddHistory(key, value)
	}

}

func (d *GenericDevice) GetValue(field string) any {
	d.valueMutex.RLock()
	defer d.valueMutex.RUnlock()
	return d.Values[field].Value
}

func (d *GenericDevice) GetMessageHandler(_ chan core.SwitchRequest, _ DeviceInterface) mqtt.MessageHandler {
	return func(client mqtt.Client, mqttMessage mqtt.Message) {
		payload := mqttMessage.Payload()
		data, err := d.protocol.Decode(payload)
		if err != nil {
			log.Printf("[%32s] Error: %s\n", d.Name, err.Error())
			return
		}

		d.parseDefaultValues(data)

		for key, value := range data {
			for _, control := range d.Controls {
				if control.Name == key {
					log.Printf("[%32s] Received new %s: %v\n", d.Name, key, value)
					d.setControlValue(key, value, false)
					continue
				}
			}
		}

		for _, sensor := range d.Sensors {
			if value, ok := data[sensor.Name]; ok {
				log.Printf("[%32s] Received new %s: %v\n", d.Name, sensor.Name, value)
				d.setSensorValue(sensor.Name, value)
			}
		}
	}
}

// AddHistory retains a recent reading in memory and persists it when a history
// database has been configured.
func (d *GenericDevice) AddHistory(field string, value any) {
	now := time.Now()
	d.mutex.Lock()
	d.Values[field].History = append(d.Values[field].History, SensorHistory{Time: now, Value: value})
	if len(d.Values[field].History) > 10 {
		d.Values[field].History = d.Values[field].History[len(d.Values[field].History)-10:]
	}
	d.mutex.Unlock()

	if d.historyDB != nil {
		if err := d.historyDB.AddSensorHistory(d.Name, field, value, now); err != nil {
			log.Printf("[%32s] Could not save %s history: %v\n", d.Name, field, err)
		}
	}
}

func (d *GenericDevice) UpdateValue() (float64, bool) {
	for _, control := range d.Controls {
		if control.NeedsSending {
			return 0, true
		}
	}
	return 0, false
}

func (d *GenericDevice) ProcessRequest(request core.SwitchRequest) {
	if request.Key == "" {
		if len(d.Controls) > 0 {
			request.Key = d.Controls[0].Name
		}
		log.Printf("[%32s] Warning: No key specified in request. Defaulting to %s\n", d.Name, request.Key)
	}

	if d.isRelativeControlRequest(request) {
		value, err := strconv.ParseFloat(request.Value, 64)
		if err != nil {
			log.Printf("[%32s] Can't convert %s to number: %s\n", d.Name, request.Value, err.Error())
			return
		}
		currentValueRaw := d.getControlValue(request.Key)
		if currentValueRaw == nil {
			currentValueRaw = "0"
		}
		currentValue, err := strconv.ParseFloat(fmt.Sprintf("%v", currentValueRaw), 64)
		if err != nil {
			log.Printf("[%32s] Can't convert to number: %s\n", d.Name, err.Error())
			return
		}
		request.Value = fmt.Sprintf("%d", int(currentValue+value))
	}
	if d.protocolName == "cbus" && (request.Key == "brightness" || request.Key == "value") {
		d.commandDuration = request.Duration
	}
	d.setControlValue(request.Key, request.Value, true)
}

func (d *GenericDevice) SetReceiverValue(key string, value any) {
	d.ProcessRequest(core.SwitchRequest{Key: key, Value: fmt.Sprint(value)})
}

func (d *GenericDevice) PublishValue(client mqtt.Client) {
	values := make(map[string]any)
	for _, control := range d.Controls {
		if control.NeedsSending {
			values[control.Name] = control.Value
			if control.Type == "scale" || control.Type == "dimmable" {
				var err error
				values[control.Name], err = strconv.Atoi(fmt.Sprintf("%v", control.Value))
				if err != nil {
					values[control.Name] = control.Value
				}
			}
		}
	}
	if len(values) == 0 {
		return
	}
	if d.protocolName == "cbus" {
		_, brightness := values["brightness"]
		_, value := values["value"]
		if brightness || value {
			values["transition"] = d.commandDuration
		}
	}
	topic, message, err := d.protocol.Encode(d.MqttTopic, values)
	if err != nil {
		log.Printf("[%32s] Error: %s\n", d.Name, err.Error())
		return
	}
	t := client.Publish(topic, 0, false, message)
	if t.Wait() && t.Error() != nil {
		log.Println(t.Error())
		return
	}

	for i := range d.Controls {
		if _, sent := values[d.Controls[i].Name]; sent {
			d.Controls[i].NeedsSending = false
		}
	}
}

func (d *GenericDevice) PollValue(client mqtt.Client) {
	values := make(map[string]any)
	for _, control := range d.Controls {
		values[control.Name] = ""
	}
	if len(values) == 0 {
		return
	}

	if err := transform.Poll(client, d.protocol, d.MqttState, values); err != nil {
		log.Printf("[%32s] Poll failed: %v", d.Name, err)
	}
}

func (d *GenericDevice) DisplaySince(field string) string {
	var idx int
	for i, sensor := range d.Sensors {
		if sensor.Name == field {
			idx = i
		}
	}
	if d.Values[field] != nil {
		if fmt.Sprintf("%v", d.Values[field].Value) == fmt.Sprintf("%v", d.Sensors[idx].ShowSince) {
			return "now"
		}
		for _, h := range d.Values[field].History {
			if fmt.Sprintf("%v", h.Value) == fmt.Sprintf("%v", d.Sensors[idx].ShowSince) {
				return h.Time.Format("15:04")
			}
		}
	}
	return "--"
}

func getIcon(deviceType string) string {
	switch deviceType {
	case "humidity":
		return "☁️"
	case "temperature":
		return "🌡️"
	case "illuminance":
		return "🔆"
	case "button":
		return "🔘"
	case "action":
		return "⚙️"
	case "presence", "occupancy":
		return "🧍"
	case "vibration":
		return "📳"
	case "contact":
		return "🚪"
	case "battery":
		return "🔋"
	case "power":
		return "⚡"
	case "light":
		return "💡"
	case "motor_speed":
		return "🌀"
	case "position":
		return "🪟"
	case "water_leak":
		return "🌊"
	case "tamper":
		return "🛡️"
	case "voc":
		return "💨"
	case "air_quality":
		return "💨"
	case "pm25":
		return "💨"
	case "formaldehyd":
		return "💨"
	case "co2":
		return "💨"
	}
	return " "
}

func (d *GenericDevice) GetConfig(name string) core.DeviceConfig {
	controls := append([]core.Control(nil), d.Controls...)
	sensors := append([]core.Sensor(nil), d.Sensors...)
	config := core.DeviceConfig{
		Name:     name,
		Protocol: d.protocolName,
		Room:     d.Room,
		Type:     "device",
		Topic:    d.MqttTopic,
		Icon:     d.Icon,
		Options: &core.ConfigOptions{
			Controls: &controls,
			Sensors:  &sensors,
		},
	}
	return config
}
