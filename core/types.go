package core

import (
	"html/template"

	"gopkg.in/yaml.v3"
)

const CycleLength = 200 // ms

type DeviceConfig struct {
	Type     string         `yaml:"type"`
	Topic    string         `yaml:"topic"`
	Name     string         `yaml:"name"`
	Label    string         `yaml:"label,omitempty"`
	Room     string         `yaml:"room,omitempty"`
	Icon     string         `yaml:"icon,omitempty"`
	Protocol string         `yaml:"protocol,omitempty"`
	Options  *ConfigOptions `yaml:"options,omitempty"`
}

// UnmarshalYAML normalizes legacy device types and the former transformer key.
func (c *DeviceConfig) UnmarshalYAML(node *yaml.Node) error {
	type plainDeviceConfig DeviceConfig
	var decoded struct {
		plainDeviceConfig `yaml:",inline"`
		LegacyTransformer string `yaml:"transformer"`
	}
	if err := node.Decode(&decoded); err != nil {
		return err
	}
	*c = DeviceConfig(decoded.plainDeviceConfig)
	if c.Protocol == "" {
		c.Protocol = decoded.LegacyTransformer
	}
	if c.Type == "zlight" {
		c.Type = "light"
	}
	if c.Type == "light" && c.Protocol == "" {
		c.Protocol = "zigbee"
	}
	return nil
}

type RuleConfig struct {
	Triggers  []TriggerConfig  `yaml:"triggers" json:"triggers"`
	Receivers []ReceiverConfig `yaml:"receivers" json:"receivers"`
}

type TriggerConfig struct {
	OnChange   bool                    `yaml:"on_change,omitempty" json:"on_change,omitempty"`
	DeviceName string                  `yaml:"device" json:"device"`
	Key        string                  `yaml:"key" json:"key"`
	Active     bool                    `yaml:"active" json:"active"`
	Condition  ReceiverConditionConfig `yaml:"condition" json:"condition"`
}

type ReceiverConditionConfig struct {
	Operator string `yaml:"operator" json:"operator"`
	Value    any    `yaml:"value" json:"value"`
	Delay    *int   `yaml:"delay" json:"delay"`
}

type ReceiverConfig struct {
	Delay      int    `yaml:"delay,omitempty" json:"delay,omitempty"`
	DeviceName string `yaml:"device" json:"device"`
	Key        string `yaml:"key" json:"key"`
	Value      string `yaml:"value" json:"value"`
}

type PanelConfig struct {
	Label   string   `yaml:"label"`
	Devices []string `yaml:"devices"`
}

type ConfigOptions struct {
	Hidden           *bool      `yaml:"hidden,omitempty"`
	Transition       *bool      `yaml:"transition,omitempty"`
	Commands         *Commands  `yaml:"commands,omitempty"`
	Sensors          *[]Sensor  `yaml:"sensors,omitempty"`
	Controls         *[]Control `yaml:"controls,omitempty"`
	Devices          *[]string  `yaml:"devices,omitempty"`
	PreventResending bool       `yaml:"prevent_resending,omitempty"`

	History *bool `yaml:"history,omitempty"`

	/* deprecated */
	Fields *[]string `yaml:"fields,omitempty"`
	/* deprecated */
	Timeout *int `yaml:"timeout,omitempty"`
	/* deprecated */
	Target *string `yaml:"target,omitempty"`
	/* deprecated */
	Min *int `yaml:"min,omitempty"`
	/* deprecated */
	Max *int `yaml:"max,omitempty"`
	/* deprecated */
	Margin *float64 `yaml:"margin,omitempty"`
}

type ControlType string

const (
	ControlTypeScale    ControlType = "scale"
	ControlTypeBool     ControlType = "bool"
	ControlTypeList     ControlType = "list"
	ControlTypeDimmable ControlType = "dimmable"
	ControlTypeColour   ControlType = "colour"
)

type Control struct {
	Name         string      `yaml:"name"`
	Icon         string      `yaml:"icon,omitempty"`
	Type         ControlType `yaml:"type"`
	Hidden       bool        `yaml:"hidden,omitempty"`
	Min          *int        `yaml:"min,omitempty"`
	Max          *int        `yaml:"max,omitempty"`
	NeedsSending bool        `yaml:"-"`
	Value        any         `yaml:"-"`
	// Bool controls can specify two strings in on, off order.
	Values any `yaml:"values,omitempty"`
}

func (c *Control) GetType() string {
	return string(c.Type)
}

type Sensor struct {
	Name       string            `yaml:"name"`
	Icon       string            `yaml:"icon,omitempty"`
	Values     []string          `yaml:"values,omitempty"`
	Hidden     bool              `yaml:"hidden,omitempty"`
	ShowSince  *string           `yaml:"show_since,omitempty"`
	History    *bool             `yaml:"history,omitempty"`
	ValueIcons map[string]string `yaml:"value_icons,omitempty"`
}

func GetIconHtml(icon string, name string) template.HTML {
	return RenderIcon(icon, name, "html")
}

func (c *Control) GetIconHtml() template.HTML {
	return GetIconHtml(c.Icon, c.Name)
}

func (s *Sensor) GetIconHtml() template.HTML {
	return GetIconHtml(s.Icon, s.Name)
}

type ServerConfig struct {
	UserPassword  string         `yaml:"user_password,omitempty" json:"-"`
	Port          int            `yaml:"port"`
	MqttServer    string         `yaml:"mqtt_server"`
	MqttPort      int            `yaml:"mqtt_port,omitempty"`
	MqttTLS       bool           `yaml:"mqtt_tls,omitempty"`
	MqttUsername  string         `yaml:"mqtt_username,omitempty"`
	MqttPassword  string         `yaml:"mqtt_password,omitempty"`
	WebRoot       string         `yaml:"webroot"`
	DatabasePath  string         `yaml:"database_path"`
	Lat           float64        `yaml:"latitude"`
	Lon           float64        `yaml:"longitude"`
	Devices       []DeviceConfig `yaml:"devices"`
	Rules         []RuleConfig   `yaml:"rules"`
	Panels        []PanelConfig  `yaml:"panels"`
	Filename      string         `yaml:"-"`
	RulesFilename string         `yaml:"-"`
}

func ToPtr[T any](v T) *T {
	return &v
}
