package app

import (
	"strings"
	"testing"
)

func TestLoadTenants(t *testing.T) {
	got, err := LoadTenants(strings.NewReader("{\"vin\":\"A\",\"tenant_id\":\"northstar\"}\n{\"vin\":\"B\",\"tenant_id\":\"metro\"}\n"))
	if err != nil || len(got) != 2 || got["A"] != "northstar" {
		t.Fatalf("LoadTenants = %#v, %v", got, err)
	}
}

func TestLoadTenantsRejectsInvalidOrDuplicateEntries(t *testing.T) {
	for _, input := range []string{
		"not json\n",
		"{}\n",
		"{\"vin\":\"A\",\"tenant_id\":\"x\"}\n{\"vin\":\"A\",\"tenant_id\":\"y\"}\n",
		"",
	} {
		if _, err := LoadTenants(strings.NewReader(input)); err == nil {
			t.Fatalf("LoadTenants accepted %q", input)
		}
	}
}
