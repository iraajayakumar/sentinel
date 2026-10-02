package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
)

func LoadTenants(reader io.Reader) (TenantMap, error) {
	result := make(TenantMap)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	line := 0
	for scanner.Scan() {
		line++
		var entry struct {
			VIN      string `json:"vin"`
			TenantID string `json:"tenant_id"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
			return nil, fmt.Errorf("decode fleet manifest line %d: %w", line, err)
		}
		if entry.VIN == "" || entry.TenantID == "" {
			return nil, fmt.Errorf("fleet manifest line %d lacks vin or tenant_id", line)
		}
		if _, exists := result[entry.VIN]; exists {
			return nil, fmt.Errorf("duplicate VIN on fleet manifest line %d", line)
		}
		result[entry.VIN] = entry.TenantID
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read fleet manifest: %w", err)
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("fleet manifest is empty")
	}
	return result, nil
}
