// Package cmd provides the ConfigVault CLI.
package cmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// CLI is the command-line interface client.
type CLI struct {
	BaseURL string
	Client  *http.Client
	Token   string
}

// NewCLI creates a new CLI instance.
func NewCLI(baseURL string) *CLI {
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	return &CLI{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Client:  &http.Client{Timeout: 30 * time.Second},
	}
}

// SetToken sets the authentication token.
func (c *CLI) SetToken(token string) {
	c.Token = token
}

// Get retrieves a config value.
func (c *CLI) Get(path string, decrypt bool) (string, error) {
	url := fmt.Sprintf("%s/api/v1/configs/%s", c.BaseURL, path)
	if decrypt {
		url += "?decrypt=true"
	}
	
	resp, err := c.doRequest("GET", url, nil)
	if err != nil {
		return "", err
	}

	var result map[string]interface{}
	json.Unmarshal(resp, &result)
	
	if val, ok := result["value"]; ok {
		return fmt.Sprintf("%v", val), nil
	}
	return "", fmt.Errorf("config not found: %s", path)
}

// Set creates or updates a config.
func (c *CLI) Set(path, value string, isSecret bool) error {
	url := fmt.Sprintf("%s/api/v1/configs", c.BaseURL)
	body := map[string]interface{}{
		"path":      path,
		"value":     value,
		"is_secret": isSecret,
		"user":      os.Getenv("USER"),
	}
	
	_, err := c.doRequest("POST", url, body)
	return err
}

// Update updates an existing config.
func (c *CLI) Update(path, value string) error {
	url := fmt.Sprintf("%s/api/v1/configs/%s", c.BaseURL, path)
	body := map[string]interface{}{
		"value": value,
		"user":  os.Getenv("USER"),
	}
	
	_, err := c.doRequest("PUT", url, body)
	return err
}

// Delete removes a config.
func (c *CLI) Delete(path string) error {
	url := fmt.Sprintf("%s/api/v1/configs/%s", c.BaseURL, path)
	_, err := c.doRequest("DELETE", url, nil)
	return err
}

// List lists all configs matching a prefix.
func (c *CLI) List(prefix string) ([]map[string]interface{}, error) {
	url := fmt.Sprintf("%s/api/v1/configs", c.BaseURL)
	if prefix != "" {
		url += "?prefix=" + prefix
	}
	
	resp, err := c.doRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	
	var result []map[string]interface{}
	json.Unmarshal(resp, &result)
	return result, nil
}

// Rollback rolls back a config to a specific version.
func (c *CLI) Rollback(path string, version int) error {
	url := fmt.Sprintf("%s/api/v1/configs/%s/rollback", c.BaseURL, path)
	body := map[string]interface{}{
		"version": version,
		"user":    os.Getenv("USER"),
	}
	
	_, err := c.doRequest("POST", url, body)
	return err
}

// Diff returns the diff between two versions.
func (c *CLI) Diff(path string, from, to int) (map[string]interface{}, error) {
	url := fmt.Sprintf("%s/api/v1/configs/%s/diff?from=%d&to=%d", c.BaseURL, path, from, to)
	resp, err := c.doRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	
	var result map[string]interface{}
	json.Unmarshal(resp, &result)
	return result, nil
}

// Versions returns the version history of a config.
func (c *CLI) Versions(path string) ([]map[string]interface{}, error) {
	url := fmt.Sprintf("%s/api/v1/configs/%s/versions", c.BaseURL, path)
	resp, err := c.doRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	
	var result []map[string]interface{}
	json.Unmarshal(resp, &result)
	return result, nil
}

// AuditLog returns the audit log.
func (c *CLI) AuditLog() ([]map[string]interface{}, error) {
	url := fmt.Sprintf("%s/api/v1/audit", c.BaseURL)
	resp, err := c.doRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	
	var result []map[string]interface{}
	json.Unmarshal(resp, &result)
	return result, nil
}

// Health returns the server health.
func (c *CLI) Health() (map[string]interface{}, error) {
	url := fmt.Sprintf("%s/health", c.BaseURL)
	resp, err := c.doRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	
	var result map[string]interface{}
	json.Unmarshal(resp, &result)
	return result, nil
}

// Interactive starts the interactive CLI mode.
func (c *CLI) Interactive() {
	reader := bufio.NewReader(os.Stdin)
	fmt.Println("ConfigVault CLI")
	fmt.Println("Type 'help' for commands, 'quit' to exit")
	
	for {
		fmt.Print("cv > ")
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		
		parts := strings.Fields(line)
		switch parts[0] {
		case "quit", "exit":
			return
		case "help":
			c.printHelp()
		case "get":
			if len(parts) < 2 {
				fmt.Println("Usage: get <path> [--decrypt]")
				continue
			}
			decrypt := len(parts) > 2 && parts[2] == "--decrypt"
			val, err := c.Get(parts[1], decrypt)
			if err != nil {
				fmt.Println("Error:", err)
			} else {
				fmt.Println(val)
			}
		case "set":
			if len(parts) < 3 {
				fmt.Println("Usage: set <path> <value> [--secret]")
				continue
			}
			isSecret := len(parts) > 3 && parts[3] == "--secret"
			if err := c.Set(parts[1], parts[2], isSecret); err != nil {
				fmt.Println("Error:", err)
			} else {
				fmt.Println("OK")
			}
		case "update":
			if len(parts) < 3 {
				fmt.Println("Usage: update <path> <value>")
				continue
			}
			if err := c.Update(parts[1], parts[2]); err != nil {
				fmt.Println("Error:", err)
			} else {
				fmt.Println("OK")
			}
		case "delete":
			if len(parts) < 2 {
				fmt.Println("Usage: delete <path>")
				continue
			}
			if err := c.Delete(parts[1]); err != nil {
				fmt.Println("Error:", err)
			} else {
				fmt.Println("OK")
			}
		case "list":
			prefix := ""
			if len(parts) > 1 {
				prefix = parts[1]
			}
			configs, err := c.List(prefix)
			if err != nil {
				fmt.Println("Error:", err)
				continue
			}
			for _, cfg := range configs {
				fmt.Printf("  %s = %v\n", cfg["path"], cfg["value"])
			}
		case "versions":
			if len(parts) < 2 {
				fmt.Println("Usage: versions <path>")
				continue
			}
			vers, err := c.Versions(parts[1])
			if err != nil {
				fmt.Println("Error:", err)
				continue
			}
			for _, v := range vers {
				fmt.Printf("  v%d: %s (%s)\n", int(v["version"].(float64)), v["operation"], v["saved_at"])
			}
		case "rollback":
			if len(parts) < 3 {
				fmt.Println("Usage: rollback <path> <version>")
				continue
			}
			var ver int
			fmt.Sscanf(parts[2], "%d", &ver)
			if err := c.Rollback(parts[1], ver); err != nil {
				fmt.Println("Error:", err)
			} else {
				fmt.Println("OK")
			}
		case "diff":
			if len(parts) < 4 {
				fmt.Println("Usage: diff <path> <from_ver> <to_ver>")
				continue
			}
			from, to := 0, 0
			fmt.Sscanf(parts[2], "%d", &from)
			fmt.Sscanf(parts[3], "%d", &to)
			d, err := c.Diff(parts[1], from, to)
			if err != nil {
				fmt.Println("Error:", err)
				continue
			}
			fmt.Printf("%v\n", d)
		case "audit":
			log, err := c.AuditLog()
			if err != nil {
				fmt.Println("Error:", err)
				continue
			}
			for _, entry := range log {
				fmt.Printf("  [%s] %s: %s by %s\n", entry["timestamp"], entry["operation"], entry["path"], entry["user"])
			}
		case "health":
			h, err := c.Health()
			if err != nil {
				fmt.Println("Error:", err)
				continue
			}
			fmt.Printf("Status: %v\n", h["status"])
		default:
			fmt.Println("Unknown command. Type 'help' for available commands.")
		}
	}
}

func (c *CLI) printHelp() {
	fmt.Println(`Available commands:
  get <path> [--decrypt]    Get a config value
  set <path> <value> [--secret]  Create a config
  update <path> <value>     Update a config
  delete <path>             Delete a config
  list [prefix]             List configs
  versions <path>           Show version history
  rollback <path> <ver>     Roll back to version
  diff <path> <from> <to>   Show diff between versions
  audit                     Show audit log
  health                    Show server health
  quit/exit                 Exit CLI`)
}

func (c *CLI) doRequest(method, url string, body interface{}) ([]byte, error) {
	var reqBody io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reqBody = bytes.NewBuffer(data)
	}
	
	req, err := http.NewRequest(method, url, reqBody)
	if err != nil {
		return nil, err
	}
	
	req.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	
	resp, err := c.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	
	if resp.StatusCode >= 400 {
		var errResp map[string]string
		json.Unmarshal(respBody, &errResp)
		if msg, ok := errResp["error"]; ok {
			return nil, fmt.Errorf("API error: %s", msg)
		}
		return nil, fmt.Errorf("API error (status %d)", resp.StatusCode)
	}
	
	return respBody, nil
}
