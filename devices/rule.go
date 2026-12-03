package devices

import (
	"fmt"
	"log"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/PhilGruber/dimmy/core"
	"github.com/google/uuid"
)

type Rule struct {
	ID               string
	Triggers         []Trigger
	Receivers        []Receiver
	SingleUse        bool
	missingTrigger   bool
	lastFiredUpdates []*time.Time
}

// ScheduledTime extracts the deadline used by time-based single-use rules.
func (r *Rule) ScheduledTime() (time.Time, bool) {
	parts := make(map[string]int)
	for _, trigger := range r.Triggers {
		if trigger.Device.GetName() != "time" || trigger.Condition == nil {
			continue
		}
		if trigger.Condition.Operator != "==" && trigger.Condition.Operator != "=" {
			continue
		}
		value, err := strconv.Atoi(fmt.Sprint(trigger.Condition.Value))
		if err != nil {
			return time.Time{}, false
		}
		parts[trigger.Key] = value
	}
	for _, key := range []string{"year", "month", "day", "hour", "minute", "second"} {
		if _, ok := parts[key]; !ok {
			return time.Time{}, false
		}
	}
	return time.Date(parts["year"], time.Month(parts["month"]), parts["day"], parts["hour"], parts["minute"], parts["second"], 0, time.Local), true
}

type Trigger struct {
	OnChange      bool
	lastObserved  any
	hasObserved   bool
	changeVersion uint64
	firedVersion  uint64
	Device        DeviceInterface
	Key           string
	Condition     *condition
}

func (t *Trigger) update(value any, timestamp time.Time) {
	changed := !t.hasObserved || !reflect.DeepEqual(t.lastObserved, value)
	if changed {
		t.changeVersion++
		t.lastObserved, t.hasObserved = value, true
	}
	t.Condition.LastValue = value
	if !t.OnChange || changed || t.Condition.LastChanged == nil {
		t.Condition.LastChanged = &timestamp
	}
}

type condition struct {
	Operator    string
	Value       any
	Delay       *int
	LastValue   any
	LastChanged *time.Time
}

func (c *condition) Clear() {
	c.LastValue = nil
	c.LastChanged = nil
}

func (c *condition) check() bool {
	needsNumeric := c.Operator == ">" || c.Operator == ">=" || c.Operator == "<" || c.Operator == "<="
	value, target, err := makeComparable(c.LastValue, c.Value, needsNumeric)
	if err != nil {
		log.Println(err)
		return false
	}

	if c.Delay != nil {
		if c.LastChanged == nil {
			return false
		}
		if time.Since(*c.LastChanged) < time.Duration(*c.Delay)*time.Second {
			return false
		}
	}

	//	fmt.Printf("\t --> Checking condition %p: %v %s %v\n", c, value, c.Operator, target)
	if value == nil || target == nil {
		return false
	}

	if reflect.TypeOf(value) != reflect.TypeOf(target) || !reflect.TypeOf(value).Comparable() {
		log.Printf("Can't compare %v [%T] and %v [%T]", value, value, target, target)
		return false
	}

	switch c.Operator {
	case "==":
		return value == target
	case "=":
		return value == target
	default:
		return value == target
	case "!=":
		return value != target
	case ">":
		switch value.(type) {
		case int:
			return value.(int) > target.(int)
		case float64:
			return value.(float64) > target.(float64)
		case int64:
			return value.(int64) > target.(int64)
		default:
			log.Printf("Can't compare %v [%T] > %v [%T]\n", value, value, target, target)
			return false
		}
	case ">=":
		switch value.(type) {
		case int:
			return value.(int) >= target.(int)
		case float64:
			return value.(float64) >= target.(float64)
		case int64:
			return value.(int64) >= target.(int64)
		default:
			log.Printf("Can't compare %v >= %v\n", value, target)
			return false
		}

	case "<":
		switch value.(type) {
		case int:
			return value.(int) < target.(int)
		case float64:
			return value.(float64) < target.(float64)
		case int64:
			return value.(int64) < target.(int64)
		default:
			log.Printf("Can't compare %v < %v\n", value, target)
			return false
		}

	case "<=":
		switch value.(type) {
		case int:
			return value.(int) <= target.(int)
		case float64:
			return value.(float64) <= target.(float64)
		case int64:
			return value.(int64) <= target.(int64)
		default:
			log.Printf("Can't compare %v <= %v\n", value, target)
			return false
		}
	}
}

type Receiver struct {
	Delay  int
	Device DeviceInterface
	Key    string
	Value  string
}

func (t *Trigger) String() string {
	return fmt.Sprintf("%s.%s %s %v", t.Device.GetName(), t.Key, t.Condition.Operator, t.Condition.Value)
}

func (r *Receiver) String() string {
	return fmt.Sprintf("Receiver %s.%s = %s", r.Device.GetName(), r.Key, r.Value)
}

func (r *Rule) String() string {
	s := fmt.Sprintf("Rule with %d triggers and %d receivers:\n", len(r.Triggers), len(r.Receivers))
	for _, trigger := range r.Triggers {
		s += fmt.Sprintf("\t%s \n", trigger.String())
	}
	for _, receiver := range r.Receivers {
		s += fmt.Sprintf("\t=> %s\n", receiver.String())
	}
	return s
}

func NewRule(config core.RuleConfig, devices map[string]DeviceInterface) *Rule {
	if err := config.Validate(); err != nil {
		log.Printf("Skipping invalid rule: %v", err)
		return nil
	}
	r := Rule{ID: uuid.NewString()}
	r.SingleUse = false
	for _, triggerConfig := range config.Triggers {
		if _, ok := devices[triggerConfig.DeviceName]; !ok {
			r.missingTrigger = true
			log.Printf("Device %s not found\n", triggerConfig.DeviceName)
			continue
		}
		trigger := Trigger{
			OnChange: triggerConfig.OnChange,
			Device:   devices[triggerConfig.DeviceName],
			Key:      triggerConfig.Key,
			Condition: core.ToPtr(condition{
				Operator: triggerConfig.Condition.Operator,
				Value:    triggerConfig.Condition.Value,
				Delay:    triggerConfig.Condition.Delay,
			}),
		}
		r.Triggers = append(r.Triggers, trigger)
		devices[triggerConfig.DeviceName].AddRule(&r)
	}

	for _, receiverConfig := range config.Receivers {
		if _, ok := devices[receiverConfig.DeviceName]; !ok {
			log.Printf("Device %s not found\n", receiverConfig.DeviceName)
			continue
		}
		receiver := Receiver{
			Delay:  receiverConfig.Delay,
			Device: devices[receiverConfig.DeviceName],
			Key:    receiverConfig.Key,
			Value:  receiverConfig.Value,
		}
		r.Receivers = append(r.Receivers, receiver)
	}

	log.Printf("Created %s\n", r.String())
	return &r
}

func (r *Rule) Fire(channel chan core.SwitchRequest) []Receiver {
	r.lastFiredUpdates = make([]*time.Time, len(r.Triggers))
	for i, trigger := range r.Triggers {
		r.lastFiredUpdates[i] = trigger.Condition.LastChanged
		if trigger.OnChange {
			r.Triggers[i].firedVersion = trigger.changeVersion
		}
	}
	log.Printf("[%32s] Firing %v\n", "Rules", r)
	requests := make(map[string]core.SwitchRequest)
	var firedReceivers []Receiver
	for _, receiver := range r.Receivers {
		if receiver.Delay > 0 {
			continue
		}

		// TODO: check if device needs aggregating - only for light

		key := receiver.Device.GetName()
		request, ok := requests[key]
		if !ok || !receiver.Device.CanAggregateCommands() {
			request = core.SwitchRequest{Device: receiver.Device.GetName()}
			if ok {
				key = receiver.Device.GetName() + uuid.New().String()
			}
		}

		switch receiver.Key {
		case "duration":
			duration, err := strconv.Atoi(receiver.Value)
			if err != nil {
				log.Printf("Error parsing duration %s: %s\n", receiver.Value, err)
				continue
			}
			request.Duration = duration
		default:
			request.Value = receiver.Value
			request.Key = receiver.Key
			request.Command = receiver.Key
		}
		requests[key] = request
		firedReceivers = append(firedReceivers, receiver)
	}

	for _, request := range requests {
		channel <- request
	}

	return firedReceivers
}

func makeComparable(value any, target any, numeric bool) (any, any, error) {
	if reflect.TypeOf(value) == reflect.TypeOf(target) {
		return value, target, nil
	}
	if value == nil || target == nil {
		return value, target, nil
	}
	if numeric {
		if text, ok := value.(string); ok {
			var err error
			value, err = strconv.ParseFloat(text, 64)
			if err != nil {
				return nil, nil, fmt.Errorf("can't convert %v [%s] to number: %s", value, reflect.TypeOf(value), err.Error())
			}
		}
	}
	switch value.(type) {
	case int:
		switch target.(type) {
		case int:
			return value, target, nil
		case float64:
			return float64(value.(int)), target, nil
		case string:
			targetInt, err := strconv.Atoi(target.(string))
			if err != nil {
				return fmt.Sprintf("%d", value), target, nil
			}
			return value, targetInt, nil
		}
	case int64:
		switch target.(type) {
		case int:
			return int(value.(int64)), target, nil
		case float64:
			return float64(value.(int64)), target, nil
		case string:
			targetInt, err := strconv.Atoi(target.(string))
			if err != nil {
				return fmt.Sprintf("%d", value), target, nil
			}
			return value, int64(targetInt), nil
		}
	case float64:
		switch target.(type) {
		case int:
			return value, float64(target.(int)), nil
		case float64:
			return value, target, nil
		case string:
			targetFloat, err := strconv.ParseFloat(target.(string), 64)
			if err != nil {
				return fmt.Sprintf("%d", value), target, nil
			}
			return value, targetFloat, nil
		}
	case string:
		switch target.(type) {
		case string:
			return value, target, nil
		case int:
			return value, fmt.Sprintf("%d", target), nil
		case float64:
			return value, fmt.Sprintf("%f", target), nil
		}
	case bool:
		switch target.(type) {
		case bool:
			return value, target, nil
		case string:
			if strings.ToLower(target.(string)) == "true" {
				return value, true, nil
			}
			if strings.ToLower(target.(string)) == "false" {
				return value, false, nil
			}
		}
	}
	return nil, nil, fmt.Errorf("can't compare %v [%s] and %v [%s]", value, reflect.TypeOf(value), target, reflect.TypeOf(target))
}

func (r *Rule) CheckTriggers() bool {
	// Removing a device must never widen the conditions of a rule.
	if r.missingTrigger {
		return false
	}
	matches := 0
	// Retained state may still match after firing; require a new reading before
	// sending the same rule's commands again.
	updated := len(r.lastFiredUpdates) != len(r.Triggers)
	for i, trigger := range r.Triggers {
		if trigger.OnChange && (trigger.changeVersion == 0 || trigger.changeVersion == trigger.firedVersion) {
			return false
		}
		if !trigger.Condition.check() {
			core.D(fmt.Sprintf("\t --> Trigger %s does not match\n", trigger.String()))
			return false
		}
		core.D(fmt.Sprintf("\t --> Trigger %s matched\n", trigger.String()))
		matches++
		if !updated && r.lastFiredUpdates[i] != trigger.Condition.LastChanged {
			updated = true
		}
	}

	return updated && matches > 0 && matches == len(r.Triggers)
}

func (t *Trigger) IsPersistent() bool {
	core.D(fmt.Sprintf("Checking if %s.%s is persistent: %v\n", t.Device.GetName(), t.Key, t.Device.IsPersistent(t.Key)))
	return t.Device.IsPersistent(t.Key)
}

func (r *Rule) ClearTriggers() {
	for _, trigger := range r.Triggers {
		if !trigger.IsPersistent() {
			trigger.Condition.Clear()
		}
	}
}

func (r *Rule) ReferencesDevice(name string) bool {
	for _, trigger := range r.Triggers {
		if trigger.Device.GetName() == name {
			return true
		}
	}
	for _, receiver := range r.Receivers {
		if receiver.Device.GetName() == name {
			return true
		}
	}
	return false
}
