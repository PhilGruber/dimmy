package main

import (
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PhilGruber/dimmy/core"
	dimmyDevices "github.com/PhilGruber/dimmy/devices"
	mqtt "github.com/eclipse/paho.mqtt.golang"
)

const (
	maxRequestBodyBytes       = 1 << 20 // 1 MiB
	sensorHistoryRetention    = 14 * 24 * time.Hour
	sensorHistoryCleanupEvery = 24 * time.Hour
	unknownDeviceRetention    = 3 * time.Hour
)

type Server struct {
	dashboards      map[string][]dimmyDevices.Panel
	devices         map[string]dimmyDevices.DeviceInterface
	unknownDevices  map[string]dimmyDevices.DeviceInterface
	unknownLastSeen map[string]time.Time
	rules           []*dimmyDevices.Rule
	channel         chan core.SwitchRequest
	config          *core.ServerConfig
	historyDB       *core.HistoryDatabase
	mqttClient      mqtt.Client
	mutex           sync.RWMutex
	rulesMutex      sync.Mutex
}

func main() {
	version := flag.Bool("version", false, "Print version")
	checkConfig := flag.Bool("check-config", false, "Initialize configuration and exit")
	flag.Parse()

	if *version {
		fmt.Printf("dimmyd version %s\n", AppVersion)
		os.Exit(0)
	}

	log.Printf("Starting up dimmyd version %s", AppVersion)

	config, err := core.LoadConfig()
	if err != nil {
		log.Println(err.Error())
		return
	}

	historyDB, err := core.OpenHistoryDatabase(config.DatabasePath)
	if err != nil {
		log.Printf("Could not open history database: %v", err)
	} else {
		log.Printf("Opened history database at %s", config.DatabasePath)
	}
	defer historyDB.Close()

	server := &Server{historyDB: historyDB}
	server.initialize(config)
	if *checkConfig {
		return
	}
	server.Start(config)
}

func (s *Server) initialize(config *core.ServerConfig) {
	s.config = config

	s.devices = make(map[string]dimmyDevices.DeviceInterface)
	s.unknownDevices = make(map[string]dimmyDevices.DeviceInterface)
	s.unknownLastSeen = make(map[string]time.Time)

	for _, deviceConfig := range config.Devices {
		switch deviceConfig.Type {
		case "motion-sensor":
			s.devices[deviceConfig.Name] = dimmyDevices.NewMotionSensor(deviceConfig)
		case "device", "sensor":
			s.devices[deviceConfig.Name] = s.newGenericDevice(deviceConfig)
		case "switch":
			s.devices[deviceConfig.Name] = dimmyDevices.NewSwitch(deviceConfig)
		case "light":
			s.devices[deviceConfig.Name] = dimmyDevices.NewLight(deviceConfig)
		case "zlight":
			s.devices[deviceConfig.Name] = dimmyDevices.NewZLight(deviceConfig)
		case "ircontrol":
			s.devices[deviceConfig.Name] = dimmyDevices.NewIrControl(deviceConfig)
		case "shell":
			s.devices[deviceConfig.Name] = dimmyDevices.NewShell(deviceConfig)
		case "group":
		default:
			log.Println("Skipping deviceConfig of unknown type '" + deviceConfig.Type + "'")
		}
	}

	s.devices["time"] = dimmyDevices.NewDimmyTime(core.DeviceConfig{Name: "time", Type: "time"}, config.Lat, config.Lon)
	s.devices["shell"] = dimmyDevices.NewShell(core.DeviceConfig{Name: "shell", Type: "shell"})

	// Parse Groups separately at the end, to make sure all referencing Devices exist at that point
	for _, device := range config.Devices {
		if device.Type == "group" {
			group := dimmyDevices.NewGroup(device, s.devices)
			if group != nil {
				s.devices[device.Name] = group
			}
		}
	}

	for _, ruleConfig := range config.Rules {
		rule := dimmyDevices.NewRule(ruleConfig, s.devices)
		if rule != nil {
			s.rules = append(s.rules, rule)
		}
	}

	s.dashboards = make(map[string][]dimmyDevices.Panel)
	s.dashboards["all"] = make([]dimmyDevices.Panel, len(config.Panels)+len(s.devices))
	s.dashboards["default"] = make([]dimmyDevices.Panel, len(config.Panels)+len(s.devices))

	devicesInPanels := make(map[string]bool)
	i := 0
	for _, panelCfg := range config.Panels {
		panel := dimmyDevices.NewPanel(panelCfg, &s.devices)
		for _, p := range panel.GetDevices() {
			devicesInPanels[p.GetName()] = true
		}
		s.dashboards["default"][i] = panel
		s.dashboards["all"][i] = panel
		i++
	}

	j := i

	for _, device := range s.devices {
		if device.IsPseudoDevice() {
			continue
		}
		if _, ok := devicesInPanels[device.GetName()]; ok {
			continue
		}
		panel := dimmyDevices.NewPanelFromDevice(device)
		if !device.GetHidden() {
			s.dashboards["default"][j] = panel
			j++
		}
		s.dashboards["all"][i] = panel
		i++
	}
	s.dashboards["default"] = s.dashboards["default"][:j]
	s.dashboards["all"] = s.dashboards["all"][:i]

	roomPanels := make(map[string]dimmyDevices.Panel)
	for _, device := range s.devices {
		room := device.GetRoom()
		if room == "" || room == "default" || room == "all" || device.IsPseudoDevice() || device.GetHidden() {
			continue
		}
		panel := roomPanels[room]
		panel.Label = room
		panel.Devices = append(panel.Devices, device)
		roomPanels[room] = panel
	}
	s.dashboards["rooms"] = make([]dimmyDevices.Panel, 0)
	for room, panel := range roomPanels {
		log.Printf("Panel %s has %d devices\n", room, len(panel.Devices))
		if len(panel.Devices) > 0 {
			s.dashboards[room] = []dimmyDevices.Panel{panel}
			s.dashboards["rooms"] = append(s.dashboards["rooms"], panel)
		}
	}

	s.channel = make(chan core.SwitchRequest, len(s.devices))
}

func (s *Server) newGenericDevice(config core.DeviceConfig) *dimmyDevices.GenericDevice {
	if s.historyDB == nil {
		return dimmyDevices.NewDevice(config)
	}
	return dimmyDevices.NewDevice(config, s.historyDB)
}

func (s *Server) Start(config *core.ServerConfig) {
	handler, err := requireUserPassword(s.routes(config.WebRoot), config.UserPassword, config.Filename)
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for now := range ticker.C {
			s.pruneUnknownDevices(now)
		}
	}()

	go s.processRequests()
	go s.eventLoop(config.MqttServer)

	log.Printf("Listening on port %d", config.Port)
	log.Fatal(newHTTPServer(fmt.Sprintf(":%d", config.Port), handler).ListenAndServe())
}

func (s *Server) routes(webRoot string) http.Handler {
	mux := http.NewServeMux()
	assets := http.FileServer(http.Dir(webRoot + "/assets"))
	mux.Handle("/assets/", http.StripPrefix("/assets/", assets))
	mux.Handle("/api/switch", s.ReceiveRequest())
	mux.Handle("/api/status", s.ShowStatus(&s.devices))
	mux.Handle("/dashboard/{dashboard}", s.ShowDashboard(webRoot))
	mux.Handle("/devices/new-devices", s.ShowUnknownDevices(webRoot))
	mux.Handle("/devices/new-devices/save", s.SaveUnknownDevice())
	mux.Handle("/devices/edit", s.EditDevices(webRoot))
	mux.Handle("/devices", s.EditDevices(webRoot))
	mux.Handle("/devices/edit/save", s.SaveDeviceEdits())
	mux.Handle("/devices/edit/delete", s.DeleteDevice())
	mux.Handle("/rules/add-single-use", s.AddSingleUseRule(webRoot))
	mux.Handle("/rules/edit", s.EditRules(webRoot))
	mux.Handle("/api/rules", s.SaveRules())
	mux.Handle("/api/rules/single-use/{id}", s.DeleteSingleUseRule())
	mux.Handle("/api/sensor-history/{device}/{sensor}", s.LoadSensorHistory(s.historyDB))
	mux.Handle("/sensor-history", s.ShowSensorHistory(webRoot))
	mux.Handle("/", s.ShowDashboard(webRoot))

	return mux
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           protectCrossOrigin(http.MaxBytesHandler(handler, maxRequestBodyBytes)),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func protectCrossOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			sameOrigin := func(value string) bool {
				origin, err := url.Parse(value)
				return err == nil && origin.User == nil && (origin.Scheme == "http" || origin.Scheme == "https") && strings.EqualFold(origin.Host, r.Host)
			}
			site := r.Header.Get("Sec-Fetch-Site")
			origin := r.Header.Get("Origin")
			if (site != "" && site != "same-origin" && site != "none") ||
				(origin != "" && !sameOrigin(origin)) ||
				(origin == "" && r.Referer() != "" && !sameOrigin(r.Referer())) {
				http.Error(w, "cross-origin state changes are forbidden", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) pruneUnknownDevices(now time.Time) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.expireUnknownDevicesLocked(now)
}

func (s *Server) expireUnknownDevicesLocked(now time.Time) {
	for name, lastSeen := range s.unknownLastSeen {
		if lastSeen.Before(now.Add(-unknownDeviceRetention)) {
			delete(s.unknownDevices, name)
			delete(s.unknownLastSeen, name)
		}
	}
}

func (s *Server) eventLoop(mqttServer string) {
	hostname, _ := os.Hostname()
	client := s.initMqtt(mqttServer, "dimmyd-"+hostname)
	s.mutex.Lock()
	s.mqttClient = client
	s.mutex.Unlock()

	for {

		s.processRules(time.Now())

		for _, device := range s.deviceSnapshot() {
			if _, ok := device.UpdateValue(); ok {
				go device.PublishValue(client)
			}
		}

		time.Sleep(core.CycleLength * time.Millisecond)
	}
}

func (s *Server) processRules(now time.Time) {
	s.rulesMutex.Lock()
	defer s.rulesMutex.Unlock()
	var firedRules []int
	var scheduled []*dimmyDevices.Rule
	for idx, rule := range s.rules {
		if !rule.CheckTriggers() {
			continue
		}
		delayed := make(map[int][]core.ReceiverConfig)
		for _, receiver := range rule.Receivers {
			if receiver.Delay > 0 {
				delayed[receiver.Delay] = append(delayed[receiver.Delay], core.ReceiverConfig{
					DeviceName: receiver.Device.GetName(), Key: receiver.Key, Value: receiver.Value,
				})
			}
		}
		if len(delayed) > 0 {
			devices := s.deviceSnapshot()
			clock, ok := devices["time"].(*dimmyDevices.DimmyTime)
			if !ok {
				log.Println("Cannot schedule delayed controls: time device is unavailable")
				continue
			}
			for delay, receivers := range delayed {
				singleUse := dimmyDevices.NewRule(core.RuleConfig{
					Triggers:  clock.CreateTriggersFromTime(now.Add(time.Duration(delay) * time.Second)),
					Receivers: receivers,
				}, devices)
				singleUse.SingleUse = true
				scheduled = append(scheduled, singleUse)
			}
		}
		rule.Fire(s.channel)
		firedRules = append(firedRules, idx)
	}
	s.clearFiredRules(firedRules)
	s.rules = append(s.rules, scheduled...)
}

// Remove fired rules from the end so earlier indices remain valid.
func (s *Server) clearFiredRules(firedRules []int) {
	for i := len(firedRules) - 1; i >= 0; i-- {
		idx := firedRules[i]
		if s.rules[idx].SingleUse {
			for _, trigger := range s.rules[idx].Triggers {
				trigger.Device.RemoveRule(s.rules[idx])
			}
			s.rules = append(s.rules[:idx], s.rules[idx+1:]...)
			continue
		}
		s.rules[idx].ClearTriggers()
	}
}

func (s *Server) processRequests() {
	for {
		request := <-s.channel
		for _, device := range strings.Split(request.Device, ",") {
			target, ok := s.getDevice(device)
			if ok {
				target.ProcessRequest(request)
			} else {
				log.Printf("Can't find device for request [%s (%s)]", device, request.Device)
			}
		}
	}
}

func (s *Server) deviceSnapshot() map[string]dimmyDevices.DeviceInterface {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	devices := make(map[string]dimmyDevices.DeviceInterface, len(s.devices))
	for name, device := range s.devices {
		devices[name] = device
	}
	return devices
}

func (s *Server) getDevice(name string) (dimmyDevices.DeviceInterface, bool) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	device, ok := s.devices[name]
	return device, ok
}

func (s *Server) mqttOptions(hostname string, clientId string) *mqtt.ClientOptions {
	opts := mqtt.NewClientOptions()
	host := strings.TrimSuffix(strings.TrimPrefix(hostname, "["), "]")
	scheme, defaultPort := "tcp", 1883
	if s.config.MqttTLS {
		scheme, defaultPort = "tls", 8883
		opts.SetTLSConfig(&tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: host,
		})
	}
	port := s.config.MqttPort
	if port == 0 {
		port = defaultPort
	}
	broker := url.URL{Scheme: scheme, Host: net.JoinHostPort(host, strconv.Itoa(port))}
	opts.AddBroker(broker.String())
	opts.SetClientID(clientId)
	opts.SetUsername(s.config.MqttUsername)
	opts.SetPassword(s.config.MqttPassword)
	// A clean session discards broker subscriptions after a disconnect.
	// OnConnect runs on both the initial connection and automatic reconnects.
	opts.SetOnConnectHandler(func(client mqtt.Client) {
		log.Printf("Connected to MQTT at %s; restoring subscriptions", hostname)
		s.subscribeMqtt(client)
	})
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) {
		log.Printf("MQTT connection lost: %v", err)
	})
	opts.SetReconnectingHandler(func(_ mqtt.Client, _ *mqtt.ClientOptions) {
		log.Printf("Reconnecting to MQTT at %s", hostname)
	})
	return opts
}

func (s *Server) subscribeMqtt(client mqtt.Client) {
	handlers := map[string][]mqtt.MessageHandler{"#": {s.DetectDevice()}}
	devices := s.deviceSnapshot()
	for _, device := range devices {
		// Groups mirror their members; they must not replace a member's handler.
		if _, group := device.(*dimmyDevices.Group); group {
			continue
		}
		if topic := device.GetMqttStateTopic(); topic != "" {
			handlers[topic] = append(handlers[topic], device.GetMessageHandler(s.channel, device))
		}
	}
	for topic, callbacks := range handlers {
		log.Printf("Subscribing to MQTT topic %s", topic)
		token := client.Subscribe(topic, 0, func(client mqtt.Client, message mqtt.Message) {
			for _, callback := range callbacks {
				callback(client, message)
			}
		})
		if !token.WaitTimeout(10 * time.Second) {
			log.Printf("MQTT subscription timed out: %s", topic)
		} else if err := token.Error(); err != nil {
			log.Printf("MQTT subscription failed for %s: %v", topic, err)
		}
	}
	for _, device := range devices {
		if _, group := device.(*dimmyDevices.Group); !group && device.GetMqttStateTopic() != "" {
			device.PollValue(client)
		}
	}
}

func (s *Server) initMqtt(hostname string, clientId string) mqtt.Client {
	opts := s.mqttOptions(hostname, clientId)
	client := mqtt.NewClient(opts)
	token := client.Connect()
	for !token.WaitTimeout(5 * time.Second) {
	}
	if err := token.Error(); err != nil {
		log.Fatal(err)
	}
	log.Println("Connected to MQTT at " + hostname)
	return client
}

func (s *Server) DetectDevice() mqtt.MessageHandler {
	log.Println("Subscribing to detect new devices")
	// Parse incoming mqtt messages for new devices
	return func(client mqtt.Client, mqttMessage mqtt.Message) {
		if IsMetaTopic(mqttMessage.Topic()) {
			return
		}
		payload := mqttMessage.Payload()
		var data map[string]any
		err := json.Unmarshal(payload, &data)
		if err != nil {
			return
		}
		topic := dimmyDevices.LikelyDeviceTopic(mqttMessage.Topic())
		s.mutex.Lock()
		defer s.mutex.Unlock()
		now := time.Now()
		s.expireUnknownDevicesLocked(now)
		if s.unknownLastSeen == nil {
			s.unknownLastSeen = make(map[string]time.Time)
		}
		for _, d := range s.devices {
			if d.GetMqttTopic() == topic || d.GetMqttStateTopic() == topic || dimmyDevices.LikelyDeviceTopic(d.GetMqttTopic()) == topic {
				// We already know this device. Nothing to do.
				return
			}
		}

		var newDevice dimmyDevices.DeviceInterface
		for name, d := range s.unknownDevices {
			if d.GetMqttTopic() == topic || d.GetMqttStateTopic() == topic {
				d.UpdateFromMessage(data)
				s.unknownLastSeen[name] = now
				return
			}
		}

		if newDevice == nil {
			newDevice = dimmyDevices.NewDeviceFromMessage(topic, data)
		}

		s.unknownDevices[newDevice.GetName()] = newDevice
		s.unknownLastSeen[newDevice.GetName()] = now
	}
}

func (s *Server) startSensorHistoryCleanup() {
	if s.historyDB == nil {
		return
	}

	runCleanup := func() {
		cutoff := time.Now().Add(-sensorHistoryRetention)
		deleted, err := s.historyDB.DeleteSensorHistoryOlderThan(cutoff)
		if err != nil {
			log.Printf("Could not clean old sensor history: %v", err)
			return
		}
		if deleted > 0 {
			log.Printf("Deleted %d sensor_history records older than %s", deleted, cutoff.Format(time.RFC3339))
		}
	}

	// Run once during startup.
	runCleanup()

	// Run periodically every 24 hours.
	go func() {
		ticker := time.NewTicker(sensorHistoryCleanupEvery)
		defer ticker.Stop()
		for range ticker.C {
			runCleanup()
		}
	}()
}

func IsMetaTopic(topic string) bool {
	r := strings.Split(topic, "/")
	if len(r) > 1 && (r[1] == "bridge" || r[1] == "901" || r[1] == "Coordinator") {
		return true
	}
	return false
}
