package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

type WorkflowConfig struct {
	GraphID     string              `yaml:"graph_id"`
	Nodes       []NodeConfig        `yaml:"nodes"`
	Transitions map[string][]string `yaml:"transitions"`
}

type NodeConfig struct {
	ID     string   `yaml:"id"`
	Prompt string   `yaml:"prompt"`
	Tools  []string `yaml:"tools"`
}

var Workflow *WorkflowConfig

func InitWorkflow() error {
	data, err := os.ReadFile("workflow.yaml")
	if err != nil {
		return err
	}

	var wf WorkflowConfig
	if err := yaml.Unmarshal(data, &wf); err != nil {
		return err
	}
	if len(wf.Nodes) == 0 {
		return fmt.Errorf("workflow.yaml 中没有节点")
	}

	Workflow = &wf
	return nil
}
