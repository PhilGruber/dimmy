package devices

import (
	"log"
	"sync/atomic"
	"time"

	"github.com/PhilGruber/dimmy/core"
	"github.com/PhilGruber/dimmy/transform"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type ZLight struct {
	Light
	StupidHack bool
	forceOff   atomic.Bool
}

func NewZLight(config core.DeviceConfig) *ZLight {
	d := &ZLight{}
	d.Icon = "💡"
	d.setBaseConfig(config)
	d.MqttState = d.protocol.StateTopic(config.Topic)

	d.Target = 0

	d.Min = 0
	d.Max = 255

	d.transition = config.Protocol == "cbus"
	d.Type = "light"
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

		if config.Options.StupidHack {
			d.StupidHack = config.Options.StupidHack
		}
	}

	d.Triggers = []string{"brightness"}
	d.persistentFields = []string{"brightness"}

	tt := time.Now()
	d.LastChanged = &tt
	d.init()
	return d
}

func (l *ZLight) ProcessRequest(request core.SwitchRequest) {
	l.Dimmable.ProcessRequest(request)
	if _, zigbee := l.protocol.(transform.ZigbeeProtocol); zigbee {
		l.forceOff.Store(request.Force && l.GetTarget() == 0)
	}
}

func (l *ZLight) UpdateValue() (float64, bool) {
	value, changed := l.Dimmable.UpdateValue()
	if value == 0 && l.GetTarget() == 0 && l.GetCurrent() == 0 {
		// A manual off request can retry even if the last send left our level at zero.
		changed = l.forceOff.Swap(false) || changed
	}
	return value, changed
}

func (l *ZLight) PublishValue(mqtt mqtt.Client) {
	tt := time.Now()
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
	l.LastChanged = &tt
	l.LastSent = newVal

	state := "OFF"
	if !zigbeeOff && (newVal > 0 || l.transition) {
		state = "ON"
	}

	msg := make(map[string]any)
	msg["state"] = state
	// An instant Zigbee off uses the on/off command. Including brightness
	// zero or a zero-length transition makes the bridge use level control.
	if !zigbeeOff {
		msg["brightness"] = newVal
	}
	if l.transition && (!zigbeeOff || l.TransitionTime > 0) {
		msg["transition"] = l.TransitionTime
	}
	topic, s, err := l.protocol.Encode(l.GetMqttTopic(), msg)
	if err != nil {
		log.Println("Error: " + err.Error())
		return
	}

	mqtt.Publish(topic, 0, false, s)

}

func (l *ZLight) GetMessageHandler(channel chan core.SwitchRequest, sw DeviceInterface) mqtt.MessageHandler {
	return func(client mqtt.Client, mqttMessage mqtt.Message) {
		payload := mqttMessage.Payload()
		data, err := l.protocol.Decode(payload)
		if err != nil {
			log.Printf("[%32s] Error: %s\n", l.Name, err.Error())
			return
		}
		if data["state"] == "OFF" {
			l.SetCurrent(0)
		} else if data["brightness"] != nil {
			brightness, ok := transform.IntValue(data["brightness"])
			if !ok {
				log.Printf("[%32s] Invalid brightness: %v", l.Name, data["brightness"])
				return
			}
			current := l.ValueToPercentage(brightness)
			if _, zigbee := l.protocol.(transform.ZigbeeProtocol); zigbee && data["state"] == "ON" && current == 0 {
				// A lamp can be on at or below its configured minimum level.
				current = 1
			}
			l.SetCurrent(current)
		}
		l.parseDefaultValues(data)
		if l.transition {
			l.setTarget(l.GetCurrent())
		}
	}
}

func (d *ZLight) GetConfig(name string) core.DeviceConfig {
	config := core.DeviceConfig{
		Name:     name,
		Protocol: d.protocolName,
		Room:     d.Room,
		Type:     "zlight",
		Icon:     d.Icon,
		Topic:    d.MqttTopic,
		Options: &core.ConfigOptions{
			Transition: &d.transition,
			Hidden:     &d.Hidden,
		},
	}
	return config
}
