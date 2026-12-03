package core

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// DeviceDeletion is a prepared removal of one device and its rule dependencies.
type DeviceDeletion struct {
	configPath, rulesPath string
	config, rules         yaml.Node
	originalRules         []byte
	RuleCount             int
}

func (d *DeviceDeletion) prepareRules(rulesPath, name string) error {
	count, err := removeDeviceRules(configMappingValue(d.config.Content[0], "rules"), name)
	if err != nil {
		return err
	}
	d.RuleCount = count
	if rulesPath == "" {
		return nil
	}
	data, err := os.ReadFile(rulesPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(data, &d.rules); err != nil {
		return err
	}
	if len(d.rules.Content) == 0 {
		return nil
	}
	count, err = removeDeviceRules(d.rules.Content[0], name)
	if err != nil {
		return err
	}
	d.RuleCount += count
	if count != 0 {
		d.rulesPath, d.originalRules = rulesPath, data
	}
	return nil
}

func removeDeviceRules(rules *yaml.Node, name string) (int, error) {
	if rules == nil || rules.Tag == "!!null" {
		return 0, nil
	}
	sequence := rules
	if rules.Kind == yaml.AliasNode {
		sequence = rules.Alias
	}
	if sequence.Kind != yaml.SequenceNode {
		return 0, errors.New("config rules must be a YAML sequence")
	}
	kept := make([]*yaml.Node, 0, len(sequence.Content))
	for _, node := range sequence.Content {
		var rule RuleConfig
		if err := node.Decode(&rule); err != nil {
			return 0, err
		}
		if !rule.ReferencesDevice(name) {
			kept = append(kept, node)
		}
	}
	count := len(sequence.Content) - len(kept)
	if count != 0 {
		if rules.Kind == yaml.AliasNode {
			rules.Kind, rules.Tag = yaml.SequenceNode, "!!seq"
			rules.Value, rules.Alias = "", nil
		}
		rules.Content = kept
	}
	return count, nil
}

// Apply stages both documents before replacing either. Write rules first so an
// interruption cannot leave active rules referencing an already removed device.
func (d *DeviceDeletion) Apply() error {
	config, err := encodeDeviceDeletion(&d.config)
	if err != nil {
		return err
	}
	configTemp, err := stageDeviceDeletion(d.configPath, config)
	if err != nil {
		return err
	}
	defer os.Remove(configTemp)
	if d.rulesPath == "" {
		return os.Rename(configTemp, d.configPath)
	}

	rules, err := encodeDeviceDeletion(&d.rules)
	if err != nil {
		return err
	}
	rulesTemp, err := stageDeviceDeletion(d.rulesPath, rules)
	if err != nil {
		return err
	}
	defer os.Remove(rulesTemp)
	backup, err := stageDeviceDeletion(d.rulesPath, d.originalRules)
	if err != nil {
		return err
	}

	if err := os.Rename(rulesTemp, d.rulesPath); err != nil {
		os.Remove(backup)
		return err
	}
	if err := os.Rename(configTemp, d.configPath); err != nil {
		if restoreErr := os.Rename(backup, d.rulesPath); restoreErr != nil {
			return errors.Join(err, fmt.Errorf("restore rules from %s: %w", backup, restoreErr))
		}
		return err
	}
	os.Remove(backup)
	return nil
}

func encodeDeviceDeletion(doc *yaml.Node) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(doc); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	// Verify that removing nodes did not leave aliases without their anchors.
	var validated yaml.Node
	if err := yaml.Unmarshal(buffer.Bytes(), &validated); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func stageDeviceDeletion(filename string, data []byte) (string, error) {
	info, err := os.Stat(filename)
	if err != nil {
		return "", err
	}
	temp, err := os.CreateTemp(filepath.Dir(filename), ".device-delete-*")
	if err != nil {
		return "", err
	}
	name := temp.Name()
	_, writeErr := temp.Write(data)
	err = errors.Join(writeErr, temp.Chmod(info.Mode().Perm()), temp.Sync(), temp.Close())
	if err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}
