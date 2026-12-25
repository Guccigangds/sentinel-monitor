package identity

import (
	"context"
	"testing"
)

func TestDetect(t *testing.T) {
	i, err := Detect(context.Background(), "1.0", "custom", "instance-7")
	if err != nil {
		t.Fatal(err)
	}
	if i.Hostname != "custom" || i.CPUCores < 1 || i.Architecture == "" || i.OperatingSystem == "" || i.AgentVersion != "1.0" {
		t.Errorf("%+v", i)
	}
	if i.MachineID != Fingerprint(" INSTANCE-7\n") || i.MachineID == Fingerprint("instance-8") || len(i.MachineID) != 64 {
		t.Errorf("machine ID %q", i.MachineID)
	}
}
