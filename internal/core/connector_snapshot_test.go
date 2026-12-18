package core

import "testing"

func TestSnapshotMissingConnectorPath(t *testing.T) {
	pm, _, cleanup := setupPairedManagers(t, ManagerConfig{}, ManagerConfig{})
	defer cleanup()
	pm.connOrder = []string{"test"}
	pm.connectors["test"] = &ConnectorStatus{State: ConnectorConnected, ActivePathID: "closed"}
	got := pm.Snapshot().Connectors[0]
	if got.State != ConnectorConnecting || got.ActivePathID != "" {
		t.Fatalf("stale connector: %+v", got)
	}
	if pm.connectors["test"].ActivePathID != "closed" {
		t.Fatal("snapshot changed state")
	}
}
