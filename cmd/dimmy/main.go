package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/PhilGruber/dimmy/core"
)

type listRequest struct {
	Value       float64 `json:"Value"`
	Type        string  `json:"Type"`
	Hidden      bool    `json:"Hidden"`
	Target      float64 `json:"Target"`
	LinkQuality *int    `json:"LinkQuality"`
	Battery     *int    `json:"Battery"`
}

type clientConfig struct {
	host     string
	port     int
	password string
}

func loadClientConfig() clientConfig {
	config := clientConfig{host: "localhost", port: 8080}
	filename := "/etc/dimmy/dimmy.conf"
	if _, err := os.Stat(filename); err != nil {
		filename = "dimmy.conf"
	}

	file, err := os.Open(filename)
	if err != nil {
		return config
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		key, value, ok := strings.Cut(strings.TrimLeft(scanner.Text(), " \t"), "=")
		if !ok {
			continue
		}
		switch key {
		case "host":
			config.host = strings.TrimSpace(value)
		case "port":
			config.port, _ = strconv.Atoi(strings.TrimSpace(value))
		case "password":
			config.password = value
		}
	}
	if err := scanner.Err(); err != nil {
		log.Fatalf("Could not read %s: %v", filename, err)
	}
	return config
}

func main() {
	config := loadClientConfig()
	password := config.password
	if value, ok := os.LookupEnv("DIMMY_PASSWORD"); ok {
		password = value
	}

	host := flag.String("host", config.host, "hostname to connect to")
	port := flag.Int("port", config.port, "port to connect to")
	flag.Func("password", "Dimmy user password (overrides DIMMY_PASSWORD and dimmy.conf)", func(value string) error {
		password = value
		return nil
	})

	key := flag.String("key", "", "Key to set on device")
	value := flag.String("value", "100", "Value to send to device")
	device := flag.String("device", "", "Device to send command to")
	duration := flag.Int("duration", 0, "Duration of the dimming curve (seconds)")
	list := flag.Bool("list", false, "List devices and their status")
	version := flag.Bool("version", false, "Print version")
	flag.Parse()

	if *version {
		fmt.Printf("dimmy client version %s\n", AppVersion)
		return
	}

	baseURL := fmt.Sprintf("http://%s:%d/api/", *host, *port)
	var request *http.Request
	var err error
	if *list {
		fmt.Println("Getting device list from " + baseURL)
		request, err = http.NewRequest(http.MethodGet, baseURL+"status", nil)
	} else {
		command := core.SwitchRequest{
			Device:   *device,
			Key:      *key,
			Value:    *value,
			Duration: *duration,
		}
		jsonRequest, _ := json.Marshal(command)
		request, err = http.NewRequest(http.MethodPost, baseURL+"switch", bytes.NewReader(jsonRequest))
	}
	if err != nil {
		log.Fatal(err)
	}
	if !*list {
		request.Header.Set("Content-Type", "application/json")
	}
	if password != "" {
		request.SetBasicAuth("dimmy", password)
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		log.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized {
		log.Fatal("Dimmy password missing or incorrect")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		log.Fatalf("Dimmy request failed: %s", response.Status)
	}

	if *list {
		var devices map[string]listRequest
		if err := json.NewDecoder(response.Body).Decode(&devices); err != nil {
			log.Fatal(err)
		}
		for name, device := range devices {
			fmt.Printf("[%-12s] %-30s %5.1f", device.Type, name, device.Value)
			if device.LinkQuality != nil {
				fmt.Printf("\tSignal: %4d%%", *device.LinkQuality)
			} else {
				fmt.Printf("\t             ")
			}
			if device.Battery != nil {
				fmt.Printf("\tBattery: %4d%%", *device.Battery)
			}
			fmt.Println()
		}
	}
}
