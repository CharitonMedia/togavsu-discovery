package acceptance

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	discovery "github.com/CharitonMedia/togavsu-discovery"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

func (k *kit) fixture(name string) string {
	k.t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		k.t.Fatal(err)
	}
	return string(b)
}

// publishMD uploads a synthetic file on matter and seeds its markdown rendition.
func (k *kit) publishMD(who, matter, name, md string) (fileID, versionID string) {
	k.t.Helper()
	fileID = k.file(who, matter, name, []byte("synthetic-source-bytes-for-"+name), nil)
	var vs struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	k.want(k.coreJSON(who, "/api/v1/files/"+fileID+"/versions", &vs), http.StatusOK)
	if len(vs.Data) == 0 {
		k.t.Fatal("no versions")
	}
	versionID = vs.Data[0].ID
	k.SeedMarkdownRendition(k.As(who), fileID, versionID, md)
	return fileID, versionID
}

func (k *kit) startSet(who, matter, fileID, direction string) map[string]any {
	k.t.Helper()
	r := k.want(k.do(who, "POST", "/api/sets", matter, map[string]any{
		"matter_id": matter, "file_id": fileID, "direction": direction,
	}), http.StatusCreated)
	var out map[string]any
	k.decode(r, &out)
	return out
}

func (k *kit) getSet(who, matter, id string) map[string]any {
	k.t.Helper()
	r := k.want(k.do(who, "GET", "/api/sets/"+id, matter, nil), http.StatusOK)
	var out map[string]any
	k.decode(r, &out)
	return out
}

func (k *kit) modQuery(q string, args ...any) int {
	k.t.Helper()
	return k.moduleCount(q, args...)
}

func (k *kit) downloadFile(who, fileID string) string {
	k.t.Helper()
	var vs struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	k.want(k.coreJSON(who, "/api/v1/files/"+fileID+"/versions", &vs), http.StatusOK)
	if len(vs.Data) == 0 {
		k.t.Fatal("no versions")
	}
	dl := k.As(who).Do("GET", "/api/v1/files/"+fileID+"/versions/"+vs.Data[0].ID+"/download", nil)
	if dl.Code != http.StatusOK {
		k.t.Fatalf("download %s: %d %s", fileID, dl.Code, dl.Body)
	}
	return dl.Body
}

func (k *kit) shareWithClient(matter, setID string) {
	k.t.Helper()
	k.want(k.do(coretest.Attorney, "POST", "/api/sets/"+setID+"/share", matter, nil), http.StatusOK)
}

// ensure module schema helpers reference discovery
var _ = discovery.ID
var _ = coretest.Admin

func str(v any) string {
	s, _ := v.(string)
	return s
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}
