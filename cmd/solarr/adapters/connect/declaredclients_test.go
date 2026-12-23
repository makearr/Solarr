package connect_test

import (
	"os"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/connect"
	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/specclient"
)

func TestADeclaredKindIsOfferedBesideTheCompiledOnesAndNeverReplacesOne(t *testing.T) {
	data, err := os.ReadFile("../../../../internal/acquiring/specclient/testdata/sabnzbd.yaml")
	if err != nil {
		t.Fatal(err)
	}
	port, err := specclient.Parse("sabnzbd-port", "SABnzbd (definition)", data)
	if err != nil {
		t.Fatal(err)
	}
	clash := port
	clash.Key = connect.ImplSABnzbd
	connect.SetDeclaredDownloadClients([]specclient.Definition{port, clash})
	t.Cleanup(func() { connect.SetDeclaredDownloadClients(nil) })

	declared, known := connect.DownloadClientDefinition("sabnzbd-port")
	if !known || declared.Protocol != download.ProtocolUsenet || declared.SecretLabel != "API key" || !declared.Categories {
		t.Errorf("declared kind = %+v, known %v", declared, known)
	}
	if compiled, _ := connect.DownloadClientDefinition(connect.ImplSABnzbd); compiled.Label != "SABnzbd" {
		t.Errorf("the compiled kind was replaced: %+v", compiled)
	}
	connect.SetDeclaredDownloadClients(nil)
	if _, known := connect.DownloadClientDefinition("sabnzbd-port"); known {
		t.Error("a removed definition is still offered")
	}
}
