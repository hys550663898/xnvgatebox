package main

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func updateFixture(t *testing.T) (*UpdateManager, *releaseInfo) {
	t.Helper()
	r := &releaseInfo{}
	if err := json.Unmarshal([]byte(`{"tag_name":"v99.0.0","assets":[{"name":"xnvgatebox-linux-`+assetArch()+`.tar.gz"},{"name":"checksums.txt"}]}`), r); err != nil {
		t.Fatal(err)
	}
	u := newUpdateManager(t.TempDir())
	u.statusPath = filepath.Join(t.TempDir(), "private", "status.json")
	u.latest = func() (*releaseInfo, error) { return r, nil }
	u.ready = func() error { return nil }
	u.alive = func(UpdateJob) bool { return true }
	u.launch = func(string, string) error { return nil }
	return u, r
}

func TestUpdateApplyConcurrentCreatesOneIndependentJob(t *testing.T) {
	u, _ := updateFixture(t)
	launches := 0
	u.launch = func(tag, id string) error {
		launches++
		if tag != "v99.0.0" || len(id) != 24 {
			t.Errorf("unexpected update identity")
		}
		return nil
	}
	var wg sync.WaitGroup
	codes := make(chan int, 12)
	for n := 0; n < 12; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			u.apply(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"expected_version":"v99.0.0"}`)))
			codes <- w.Code
		}()
	}
	wg.Wait()
	close(codes)
	accepted := 0
	for c := range codes {
		if c == 202 {
			accepted++
		} else if c != 409 {
			t.Fatalf("HTTP %d", c)
		}
	}
	if accepted != 1 || launches != 1 {
		t.Fatalf("accepted=%d launches=%d", accepted, launches)
	}
	j, err := u.readJob()
	if err != nil || j.Unit != "xnvgatebox-update" || j.Status != "running" {
		t.Fatalf("job=%+v err=%v", j, err)
	}
	s, _ := os.Stat(u.statusPath)
	if s.Mode().Perm() != 0600 {
		t.Fatal("job permissions")
	}
}

func TestUpdateRejectsChangedVersionBadReleaseAndUnsupportedInstance(t *testing.T) {
	for _, c := range []string{"changed", "asset", "draft", "prerelease", "tag", "instance", "lookup"} {
		t.Run(c, func(t *testing.T) {
			u, r := updateFixture(t)
			launches := 0
			u.launch = func(string, string) error { launches++; return nil }
			expected := "v99.0.0"
			switch c {
			case "changed":
				expected = "v98.0.0"
			case "asset":
				r.Assets = nil
			case "draft":
				r.Draft = true
			case "prerelease":
				r.Prerelease = true
			case "tag":
				r.TagName = "v99.0.0;injection"
			case "instance":
				u.ready = func() error { return errors.New("unsupported instance") }
			case "lookup":
				u.latest = func() (*releaseInfo, error) { return nil, errors.New("secret-bearing upstream error") }
			}
			w := httptest.NewRecorder()
			u.apply(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"expected_version":"`+expected+`"}`)))
			if w.Code != 409 && w.Code != 502 {
				t.Fatalf("HTTP %d", w.Code)
			}
			if launches != 0 || strings.Contains(w.Body.String(), "secret-bearing") {
				t.Fatal("unsafe update")
			}
		})
	}
}

func TestUpdateNoDowngradeOrSameVersionLaunch(t *testing.T) {
	previous := version
	version = "v99.0.0"
	defer func() { version = previous }()
	u, _ := updateFixture(t)
	u.launch = func(string, string) error { t.Fatal("same version launched"); return nil }
	w := httptest.NewRecorder()
	u.apply(w, httptest.NewRequest("POST", "/", nil))
	if w.Code != 200 {
		t.Fatalf("HTTP %d", w.Code)
	}
}

func TestUpdateLaunchFailurePersistsSafeStatus(t *testing.T) {
	u, _ := updateFixture(t)
	u.launch = func(string, string) error { return errors.New("private-command-details") }
	w := httptest.NewRecorder()
	u.apply(w, httptest.NewRequest("POST", "/", nil))
	j, err := u.readJob()
	if w.Code != 500 || err != nil || j.Status != "failed" || strings.Contains(w.Body.String(), "private-command-details") {
		t.Fatal("launch failure handling")
	}
}

func TestUpdateStatusWhitelistsPrivateFieldsAndDoesNotRewriteWorkerFile(t *testing.T) {
	u, _ := updateFixture(t)
	u.alive = func(UpdateJob) bool { return false }
	j := UpdateJob{ID: "test", Status: "running", UpdatedAt: float64(time.Now().Add(-time.Minute).Unix()), PID: os.Getpid(), ProcessStart: "private-start", BootID: "private-boot", Unit: "xnvgatebox-update"}
	blob, _ := json.Marshal(j)
	os.MkdirAll(filepath.Dir(u.statusPath), 0700)
	os.WriteFile(u.statusPath, blob, 0600)
	w := httptest.NewRecorder()
	u.status(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "interrupted") {
		t.Fatal("dead worker not reported")
	}
	for _, private := range []string{"private-start", "private-boot", `"pid"`, `"unit"`} {
		if strings.Contains(w.Body.String(), private) {
			t.Fatal("private status exposed")
		}
	}
	after, _ := os.ReadFile(u.statusPath)
	if string(after) != string(blob) {
		t.Fatal("status reader modified worker record")
	}
}

func TestUpdateFingerprintRejectsPIDReuseAndOtherBoot(t *testing.T) {
	start, boot := processFingerprint(os.Getpid())
	if start == "" || boot == "" {
		t.Fatal("missing Linux process identity")
	}
	j := UpdateJob{PID: os.Getpid(), ProcessStart: start, BootID: boot}
	if !updateJobAlive(j) {
		t.Fatal("current process not recognized")
	}
	j.ProcessStart += "x"
	if updateJobAlive(j) {
		t.Fatal("PID reuse accepted")
	}
	j.ProcessStart = start
	j.BootID += "x"
	if updateJobAlive(j) {
		t.Fatal("different boot accepted")
	}
}

func TestUpdateMalformedJobAndInvalidLaunchArguments(t *testing.T) {
	u, _ := updateFixture(t)
	os.MkdirAll(filepath.Dir(u.statusPath), 0700)
	os.WriteFile(u.statusPath, []byte("broken"), 0600)
	w := httptest.NewRecorder()
	u.apply(w, httptest.NewRequest("POST", "/", nil))
	if w.Code != 500 {
		t.Fatal("corrupt job overwritten")
	}
	for _, tag := range []string{"v1.2.3/../bad", "v1.2.3-rc1", "v-1.2.3", "latest"} {
		if validReleaseTag(tag) || launchCompleteUpdate(tag, "bad") == nil {
			t.Fatal("invalid tag accepted")
		}
	}
}

func releaseFixture(t *testing.T, tag string) *releaseInfo {
	t.Helper()
	r := &releaseInfo{}
	body := `{"tag_name":"` + tag + `","published_at":"2026-01-01T00:00:00Z","assets":[{"name":"xnvgatebox-linux-` + assetArch() + `.tar.gz"},{"name":"checksums.txt"}]}`
	if err := json.Unmarshal([]byte(body), r); err != nil {
		t.Fatal(err)
	}
	return r
}

func updateRollbackFixture(t *testing.T) *UpdateManager {
	t.Helper()
	previous := version
	version = "v2.0.0"
	t.Cleanup(func() { version = previous })
	u, _ := updateFixture(t)
	u.listReleases = func() ([]*releaseInfo, error) {
		return []*releaseInfo{
			releaseFixture(t, "v2.1.0"),
			releaseFixture(t, "v2.0.0"),
			releaseFixture(t, "v1.9.0"),
		}, nil
	}
	return u
}

func TestUpdateReleasesListDirections(t *testing.T) {
	u := updateRollbackFixture(t)
	w := httptest.NewRecorder()
	u.releases(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
	}
	var out struct {
		Current  string `json:"current"`
		Releases []struct {
			Tag       string `json:"tag"`
			Direction string `json:"direction"`
		} `json:"releases"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	want := []string{"upgrade", "current", "rollback"}
	if out.Current != "v2.0.0" || len(out.Releases) != len(want) {
		t.Fatalf("unexpected list: %+v", out)
	}
	for i, direction := range want {
		if out.Releases[i].Direction != direction {
			t.Fatalf("release %d direction=%s want %s", i, out.Releases[i].Direction, direction)
		}
	}
}

func TestUpdateApplyRollbackTargetLaunches(t *testing.T) {
	u := updateRollbackFixture(t)
	launched := ""
	u.launch = func(tag, id string) error { launched = tag; return nil }
	w := httptest.NewRecorder()
	u.apply(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"target_version":"v1.9.0"}`)))
	if w.Code != 202 || launched != "v1.9.0" {
		t.Fatalf("HTTP %d launched=%q body=%s", w.Code, launched, w.Body.String())
	}
	j, err := u.readJob()
	if err != nil || j.Target != "v1.9.0" || !strings.Contains(j.Message, "回退") {
		t.Fatalf("job=%+v err=%v", j, err)
	}
}

func TestUpdateApplyTargetRejected(t *testing.T) {
	for _, c := range []struct {
		target string
		code   int
	}{
		{"v1.8.0", 409},           // 不在正式发布列表
		{"v1.9.0;injection", 400}, // 标签格式无效
		{"v2.0.0", 200},           // 已是该版本，不启动任务
	} {
		u := updateRollbackFixture(t)
		u.launch = func(string, string) error { t.Fatal("rejected target launched"); return nil }
		w := httptest.NewRecorder()
		u.apply(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"target_version":"`+c.target+`"}`)))
		if w.Code != c.code {
			t.Fatalf("target %s: HTTP %d want %d body=%s", c.target, w.Code, c.code, w.Body.String())
		}
	}
}
