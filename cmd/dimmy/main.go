package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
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

func loadClientConfig() (*string, *int, string) {
	var filename string

	var port = 8080
	var host = "localhost"
	var password string

	if _, err := os.Stat("/etc/dimmy/dimmy.conf"); err == nil {
		filename = "/etc/dimmy/dimmy.conf"
	} else if _, err2 := os.Stat("dimmy.conf"); err2 == nil {
		filename = "dimmy.conf"
	} else {
		return &host, &port, password
	}

	file, err := os.Open(filename)

	if err != nil {
		return &host, &port, password
	}
	defer func(file *os.File) {
		err := file.Close()
		if err != nil {
			log.Println("Error: " + err.Error())
		}
	}(file)

	reader := bufio.NewReader(file)
	var line string
	for {
		line, err = reader.ReadString('\n')
		if len(line) == 0 {
			break
		}
		entry := strings.TrimRight(strings.TrimLeft(line, " \t"), "\r\n")
		if value, ok := strings.CutPrefix(entry, "password="); ok {
			password = value
		}
		line = strings.TrimSpace(line)

		if strings.Contains(line, "=") {
			kv := strings.Split(line, "=")
			if kv[0] == "host" {
				host = kv[1]
			}
			if kv[0] == "port" {
				port, _ = strconv.Atoi(kv[1])
			}
		}
		if err != nil {
			break
		}
	}
	return &host, &port, password
}

func main() {

	host, port, password := loadClientConfig()
	if value, ok := os.LookupEnv("DIMMY_PASSWORD"); ok {
		password = value
	}
	flag.Func("password", "Dimmy user password (overrides DIMMY_PASSWORD and dimmy.conf)", func(value string) error {
		password = value
		return nil
	})
	host = flag.String("host", *host, "hostname to connect to")
	port = flag.Int("port", *port, "port to connect to")

	key := flag.String("key", "", "Key to set on device")
	value := flag.String("value", "100", "Value to send to device")
	device := flag.String("device", "", "Device to send command to")
	duration := flag.Int("duration", 0, "Duration of the dimming curve (seconds)")
	list := flag.Bool("list", false, "List devices and their status")
	version := flag.Bool("version", false, "Print version")
	flag.Parse()

	if *version {
		fmt.Printf("dimmy client version %s\n", AppVersion)
		os.Exit(0)
	}

	url := fmt.Sprintf("http://%s:%d/api/", *host, *port)

	if *list {
		fmt.Println("Getting device list from " + url)
		request, err := http.NewRequest(http.MethodGet, url+"status", nil)
		if err != nil {
			log.Fatal(err)
		}
		response, err := sendRequest(request, password)
		if err != nil {
			log.Println("Error: " + err.Error())
			os.Exit(1)
		}
		defer func(Body io.ReadCloser) {
			err := Body.Close()
			if err != nil {
				log.Println("Error: " + err.Error())
			}
		}(response.Body)

		body, err := io.ReadAll(response.Body)

		var devices map[string]listRequest
		err = json.Unmarshal(body, &devices)
		if err != nil {
			log.Fatal("Error: " + err.Error())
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
		os.Exit(0)
	}

	request := core.SwitchRequest{
		Device:   *device,
		Key:      *key,
		Value:    *value,
		Duration: *duration,
	}
	jsonRequest, _ := json.Marshal(request)

	httpRequest, err := http.NewRequest(http.MethodPost, url+"switch", bytes.NewBuffer(jsonRequest))
	if err != nil {
		log.Fatal(err)
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	response, err := sendRequest(httpRequest, password)
	if err != nil {
		log.Fatal("Error: " + err.Error())
	}
	response.Body.Close()
}

func sendRequest(request *http.Request, password string) (*http.Response, error) {
	if password != "" {
		request.SetBasicAuth("dimmy", password)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode == http.StatusUnauthorized {
		response.Body.Close()
		return nil, fmt.Errorf("Dimmy password missing or incorrect")
	}
	return response, nil
}
