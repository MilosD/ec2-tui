// ec2_tui.go
// A single-file TUI to create EC2 instances using Bubble Tea and Lip Gloss.
// Usage:
// 1. Ensure you have AWS credentials set (environment variables or shared config).
// 2. go mod init example.com/ec2tui
// 3. go get ./...
// 4. go run ec2_tui.go

package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	bubbletea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Styles
var (
	titleStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("5")).Render
	labelStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render
	inputStyle   = lipgloss.NewStyle().Padding(0, 1).Render
	buttonStyle  = lipgloss.NewStyle().Background(lipgloss.Color("10")).Foreground(lipgloss.Color("0")).Padding(0, 1).Render
	errStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Bold(true).Render
	successStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Bold(true).Render
)

// Messages from async AWS call
type awsResultMsg struct {
	InstanceIDs []string
	Err         error
}

// Model
type model struct {
	inputs      []textinput.Model
	focused     int
	submitLabel string
	status      string
	awsSpinner  spinner.Model
	loading     bool
}

func initialModel() model {
	m := model{
		inputs:      make([]textinput.Model, 6),
		submitLabel: "Create",
		status:      "",
		loading:     false,
	}

	// Region
	ti := textinput.New()
	ti.Placeholder = "us-east-1"
	ti.Prompt = "Region: "
	ti.CharLimit = 64
	m.inputs[0] = ti

	// AMI
	ti = textinput.New()
	ti.Placeholder = "ami-0123456789abcdef0"
	ti.Prompt = "AMI ID: "
	m.inputs[1] = ti

	// Instance Type
	ti = textinput.New()
	ti.Placeholder = "t3.micro"
	ti.Prompt = "Instance Type: "
	m.inputs[2] = ti

	// Key Name
	ti = textinput.New()
	ti.Placeholder = "my-key-pair"
	ti.Prompt = "Key Name (optional): "
	m.inputs[3] = ti

	// Security Group
	ti = textinput.New()
	ti.Placeholder = "sg-0123456789abcdef0"
	ti.Prompt = "Security Group ID (comma sep optional): "
	m.inputs[4] = ti

	// Count
	ti = textinput.New()
	ti.Placeholder = "1"
	ti.Prompt = "Instance Count: "
	m.inputs[5] = ti

	// focus first
	m.inputs[0].Focus()

	// spinner
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	m.awsSpinner = sp

	return m
}

func (m model) Init() bubbletea.Cmd {
	return textinput.Blink
}

func (m model) Update(msg bubbletea.Msg) (bubbletea.Model, bubbletea.Cmd) {
	var cmds []bubbletea.Cmd
	switch msg := msg.(type) {
	case bubbletea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q":
			return m, bubbletea.Quit
		case "tab", "shift+tab", "enter", "up", "down":
			// navigation
			if msg.String() == "enter" && m.focused == len(m.inputs) {
				// submit
				return m, m.submitCmd()
			}

			if msg.String() == "up" {
				m.focused--
				if m.focused < 0 {
					m.focused = len(m.inputs)
				}
			} else if msg.String() == "down" || msg.String() == "tab" {
				m.focused++
				if m.focused > len(m.inputs) {
					m.focused = 0
				}
			} else if msg.String() == "shift+tab" {
				m.focused--
				if m.focused < 0 {
					m.focused = len(m.inputs)
				}
			}

			// manage focus for text inputs
			for i := range m.inputs {
				if i == m.focused {
					m.inputs[i].Focus()
					m.inputs[i].PromptStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("12"))
				} else {
					m.inputs[i].Blur()
				}
			}
		}

	case awsResultMsg:
		m.loading = false
		if msg.Err != nil {
			m.status = errStyle(fmt.Sprintf("Error: %v", msg.Err))
		} else {
			m.status = successStyle("Created: ") + strings.Join(msg.InstanceIDs, ", ")
		}
		return m, nil

	case spinner.TickMsg:
		var cmd bubbletea.Cmd
		m.awsSpinner, cmd = m.awsSpinner.Update(msg)
		return m, cmd
	}

	// update text inputs
	for i := range m.inputs {
		if i == m.focused {
			var cmd bubbletea.Cmd
			m.inputs[i], cmd = m.inputs[i].Update(msg)
			cmds = append(cmds, cmd)
		} else {
			m.inputs[i], _ = m.inputs[i].Update(msg)
		}
	}

	return m, bubbletea.Batch(cmds...)
}

func (m model) View() string {
	var b strings.Builder
	b.WriteString(titleStyle("EC2 Instance Creator (TUI)") + "\n")
	b.WriteString("Use TAB / ↑ ↓ to move, Enter to submit, q to quit\n\n")

	for i := range m.inputs {
		label := m.inputs[i].Prompt
		b.WriteString(labelStyle(label) + " ")
		b.WriteString(inputStyle(m.inputs[i].View()) + "\n")
	}

	// submit button
	btn := buttonStyle("[ " + m.submitLabel + " ]")
	b.WriteString("\n" + btn + "  ")

	if m.loading {
		b.WriteString(m.awsSpinner.View() + " Creating...\n")
	} else {
		b.WriteString("\n")
	}

	if m.status != "" {
		b.WriteString("\n" + m.status + "\n")
	}

	return b.String()
}

// submitCmd triggers the AWS create operation asynchronously
func (m model) submitCmd() bubbletea.Cmd {
	return func() bubbletea.Msg {
		// gather values
		region := strings.TrimSpace(m.inputs[0].Value())
		ami := strings.TrimSpace(m.inputs[1].Value())
		itype := strings.TrimSpace(m.inputs[2].Value())
		key := strings.TrimSpace(m.inputs[3].Value())
		sgRaw := strings.TrimSpace(m.inputs[4].Value())
		countStr := strings.TrimSpace(m.inputs[5].Value())
		instanceProfile := strings.TrimSpace(m.inputs[6].Value())

		if region == "" {
			region = "us-east-1"
		}
		if countStr == "" {
			countStr = "1"
		}
		count, err := strconv.Atoi(countStr)
		if err != nil || count < 1 {
			return awsResultMsg{Err: fmt.Errorf("invalid instance count: %s", countStr)}
		}

		var sgs []string
		if sgRaw != "" {
			for _, p := range strings.Split(sgRaw, ",") {
				s := strings.TrimSpace(p)
				if s != "" {
					sgs = append(sgs, s)
				}
			}
		}

		// start AWS call
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(region))
		if err != nil {
			return awsResultMsg{Err: fmt.Errorf("failed to load AWS config: %w", err)}
		}

		ec2client := ec2.NewFromConfig(cfg)

		runInput := &ec2.RunInstancesInput{
			ImageId:            &ami,
			InstanceType:       ec2types.InstanceType(itype),
			MinCount:           int32Ptr(1),
			MaxCount:           int32Ptr(int32(count)),
			IamInstanceProfile: instanceProfile,
		}
		if key != "" {
			runInput.KeyName = &key
		}
		if len(sgs) > 0 {
			runInput.SecurityGroupIds = sgs
		}

		out, err := ec2client.RunInstances(ctx, runInput)
		if err != nil {
			return awsResultMsg{Err: err}
		}

		// collect instance ids
		ids := make([]string, 0, len(out.Instances))
		for _, ins := range out.Instances {
			if ins.InstanceId != nil {
				ids = append(ids, *ins.InstanceId)
			}
		}

		// optionally tag the instances with a default Name tag
		if len(ids) > 0 {
			_, _ = ec2client.CreateTags(ctx, &ec2.CreateTagsInput{
				Resources: ids,
				Tags:      []ec2types.Tag{{Key: stringPtr("Name"), Value: stringPtr("ec2-tui-instance")}},
			})
		}

		return awsResultMsg{InstanceIDs: ids, Err: nil}
	}
}

// helpers
func int32Ptr(i int32) *int32    { return &i }
func stringPtr(s string) *string { return &s }

func main() {
	m := initialModel()

	p := bubbletea.NewProgram(m)
	// Inform user about AWS credentials if not present
	if os.Getenv("AWS_ACCESS_KEY_ID") == "" && os.Getenv("AWS_PROFILE") == "" {
		fmt.Println("Warning: No AWS_ACCESS_KEY_ID or AWS_PROFILE detected. Fallback to default provider chain will be used — ensure credentials are available.")
	}

	if err := p.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "Error running program: %v\n", err)
		os.Exit(1)
	}
}
