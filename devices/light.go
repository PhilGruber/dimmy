package devices

import (
	"encoding/json"
	"log"
	"math"
	"sync/atomic"
	"time"

	"github.com/PhilGruber/dimmy/core"
	"github.com/PhilGruber/dimmy/transform"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type Light struct {
	Dimmable
	forceOff atomic.Bool
}

type lightStateMessage struct {
	Value int    `json:"Dimmer"`
	State string `json:"POWER"`
}

func NewLight(config core.DeviceConfig) *Light {
	d := Light{}
	d.Icon = "💡"
	d.setBaseConfig(config)

	d.persistentFields = []string{"brightness"}

	d.MqttState = d.protocol.StateTopic(config.Topic)

	d.Target = 0

	d.transition = config.Protocol == "cbus"

	d.Min = 0
	d.Max = 255
	if config.Protocol == "tasmota" {
		d.Max = 100
	}

	d.Receivers = []string{"brightness", "duration"}

	if config.Options != nil {
		if config.Options.Min != nil {
			d.Min = *config.Options.Min
		}
		if config.Options.Max != nil {
			d.Max = *config.Options.Max
		}
		if config.Options.Transition != nil {
			d.transition = *config.Options.Transition
		}
	}

	tt := time.Now()
	d.LastChanged = &tt
	d.Type = "light"
	d.Triggers = []string{"brightness"}

	d.init()

	return &d
}

func (l *Light) SetReceiverValue(key string, value interface{}) {
	switch key {
	case "brightness":
		brightness, ok := value.(float64)
		if !ok {
			log.Printf("[%32s] Invalid brightness: %v", l.Name, value)
			return
		}
		l.setTarget(brightness)
		log.Printf("[%32s] Setting brightness to %f\n", l.GetName(), brightness)
	case "duration":
		duration, ok := transform.IntValue(value)
		if !ok {
			log.Printf("[%32s] Invalid duration: %v", l.Name, value)
			return
		}
		log.Printf("[%32s] Setting duration to %d seconds\n", l.GetName(), duration)
	}
}

func (l *Light) ProcessRequest(request core.SwitchRequest) {
	l.Dimmable.ProcessRequest(request)
	if _, zigbee := l.protocol.(transform.ZigbeeProtocol); zigbee {
		l.forceOff.Store(request.Force && l.GetTarget() == 0)
	}
}

func (l *Light) UpdateValue() (float64, bool) {
	value, changed := l.Dimmable.UpdateValue()
	if value == 0 && l.GetTarget() == 0 && l.GetCurrent() == 0 {
		// A manual off request can retry even if the last send left our level at zero.
		changed = l.forceOff.Swap(false) || changed
	}
	return value, changed
}

func (l *Light) PublishValue(client mqtt.Client) {
	current := l.GetCurrent()
	newVal := l.PercentageToValue(current)
	_, zigbee := l.protocol.(transform.ZigbeeProtocol)
	zigbeeOff := zigbee && current == 0
	if zigbeeOff {
		newVal = 0
	} else if zigbee {
		newVal = max(1, newVal)
	}
	if newVal == l.LastSent && !zigbeeOff {
		return
	}
	now := time.Now()
	l.LastChanged = &now
	l.LastSent = newVal

	data := make(map[string]any)
	if zigbeeOff {
		// Instant Zigbee off uses the on/off command without a brightness level.
		data["state"] = "OFF"
	} else {
		data["brightness"] = newVal
		if zigbee {
			data["state"] = "ON"
		}
	}
	if l.transition && (!zigbeeOff || l.TransitionTime > 0) {
		data["transition"] = l.TransitionTime
	}
	topic, payload, err := l.protocol.Encode(l.GetMqttTopic(), data)
	if err != nil {
		log.Println("Error: " + err.Error())
		return
	}
	client.Publish(topic, 0, false, payload)
}

func (l *Light) GetMessageHandler(chan core.SwitchRequest, DeviceInterface) mqtt.MessageHandler {
	return func(_ mqtt.Client, message mqtt.Message) {
		data, err := l.protocol.Decode(message.Payload())
		if err != nil {
			log.Printf("[%32s] Error: %s\n", l.Name, err.Error())
			return
		}

		_, zigbee := l.protocol.(transform.ZigbeeProtocol)
		if !zigbee && !l.transition && math.Round(l.GetTarget()) != math.Round(l.GetCurrent()) {
			return
		}
		state, brightness := data["state"], data["brightness"]
		if state == "OFF" || brightness != nil || !zigbee {
			percentage := 0.0
			if state != "OFF" {
				value, ok := transform.IntValue(brightness)
				if !ok {
					log.Printf("[%32s] Invalid light value: %v", l.Name, brightness)
					return
				}
				percentage = l.ValueToPercentage(value)
				if zigbee && state == "ON" && percentage == 0 {
					// A lamp can be on at its configured minimum level.
					percentage = 1
				}
			}
			if !zigbee {
				l.setTarget(percentage)
			}
			l.SetCurrent(percentage)
		}
		l.parseDefaultValues(data)
		if zigbee && l.transition {
			l.setTarget(l.GetCurrent())
		}
	}
}

func (l *Light) PercentageToValue(percentage float64) int {
	if percentage <= 1.0 {
		return l.GetMin() + int(math.Round(percentage))
	}
	return l.GetMin() + 1 + int(float64(l.GetMax()-l.GetMin()-1)*(percentage-1)/99)
}

func (l *Light) ValueToPercentage(value int) float64 {
	if value <= l.GetMin() {
		return 0
	}
	if value <= l.GetMin()+1 {
		return 1
	}
	if value >= l.GetMax() {
		return 100
	}
	return 1 + float64(value-l.GetMin()-1)*99/float64(l.GetMax()-l.GetMin()-1)
}

func (d *Light) GetConfig(name string) core.DeviceConfig {
	config := core.DeviceConfig{
		Name:     name,
		Protocol: d.protocolName,
		Room:     d.Room,
		Type:     "light",
		Icon:     d.Icon,
		Topic:    d.MqttTopic,
		Options: &core.ConfigOptions{
			Transition: &d.transition,
			Hidden:     &d.Hidden,
		},
	}
	return config
}

func (d *Light) GetMqttTopic() string {
	return d.MqttTopic
}

func (l *Light) PollValue(client mqtt.Client) {
	if err := transform.Poll(client, l.protocol, l.MqttState, map[string]any{"brightness": 0}); err != nil {
		log.Printf("[%32s] Poll failed: %v", l.Name, err)
	}
}

// Lights expose brightness while other device types retain their value field.
func (l *Light) MarshalJSON() ([]byte, error) {
	type lightData Light
	return marshalBrightness((*lightData)(l))
}

func marshalBrightness(device any) ([]byte, error) {
	data, err := json.Marshal(device)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	fields["brightness"] = fields["value"]
	delete(fields, "value")
	return json.Marshal(fields)
}
