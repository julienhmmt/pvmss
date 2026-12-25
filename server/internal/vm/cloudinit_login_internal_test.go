package vm

import (
	"errors"
	"pvmss/server/internal/cluster"
	"slices"
	"strings"
	"testing"
)

const (
	testLoginUser  = "alice"
	testEd25519Key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8g"
)

func cloudInitTemplate() cluster.TemplateVM {
	return cluster.TemplateVM{VMID: 9000, OSType: "l26", CloudInitCapable: true}
}

func TestResolveCloudInitLogin_Rejects(t *testing.T) {
	t.Parallel()

	const password = "correct horse"

	tests := map[string]CloudInitRequest{
		"root":                  {User: "root", Password: password},
		"no user":               {Password: password},
		"yaml boolean":          {User: "yes", Password: password},
		"line break in user":    {User: "alice\nruncmd", Password: password},
		"upper case user":       {User: "Alice", Password: password},
		"no credential":         {User: testLoginUser},
		"short password":        {User: testLoginUser, Password: "short"},
		"accented password":     {User: testLoginUser, Password: "motdepassé"},
		"line break in secret":  {User: testLoginUser, Password: "password\nx"},
		"private key":           {User: testLoginUser, SSHKeys: []string{"-----BEGIN OPENSSH PRIVATE KEY-----"}},
		"two keys in one entry": {User: testLoginUser, SSHKeys: []string{testEd25519Key + "\n" + testEd25519Key}},
		"key options":           {User: testLoginUser, SSHKeys: []string{`command="id" ` + testEd25519Key}},
		"blank key":             {User: testLoginUser, SSHKeys: []string{""}},
		"too many keys":         {User: testLoginUser, SSHKeys: slices.Repeat([]string{testEd25519Key}, maxCloudInitSSHKeys+1)},
	}

	for name, req := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := resolveCloudInitLogin(&req, cloudInitTemplate())
			if !errors.Is(err, ErrInvalidCloudInit) {
				t.Fatalf("err = %v, want ErrInvalidCloudInit", err)
			}

			if req.Password != "" && strings.Contains(err.Error(), req.Password) {
				t.Errorf("error repeats the password: %v", err)
			}
		})
	}
}

func TestResolveCloudInitLogin_NormalizesKeys(t *testing.T) {
	t.Parallel()

	req := CloudInitRequest{User: testLoginUser, SSHKeys: []string{
		"  " + testEd25519Key + "  alice@laptop ",
		testEd25519Key + " work: laptop #2",
	}}

	login, err := resolveCloudInitLogin(&req, cloudInitTemplate())
	if err != nil {
		t.Fatalf("resolveCloudInitLogin: %v", err)
	}

	want := []string{testEd25519Key + " alice@laptop", testEd25519Key}
	if !slices.Equal(login.SSHKeys, want) {
		t.Errorf("keys = %q, want %q", login.SSHKeys, want)
	}
}

func TestResolveCloudInitLogin_Template(t *testing.T) {
	t.Parallel()

	req := &CloudInitRequest{User: testLoginUser, Password: "correct horse"}

	noDrive := cloudInitTemplate()
	noDrive.CloudInitCapable = false

	windows := cloudInitTemplate()
	windows.OSType = "win11"

	custom := cloudInitTemplate()
	custom.CustomUserData = true

	for name, tmpl := range map[string]cluster.TemplateVM{"no drive": noDrive, "windows": windows, "custom user-data": custom} {
		if _, err := resolveCloudInitLogin(req, tmpl); !errors.Is(err, ErrInvalidCloudInit) {
			t.Errorf("%s: err = %v, want ErrInvalidCloudInit", name, err)
		}
	}

	if login, err := resolveCloudInitLogin(req, cluster.TemplateVM{}); err != nil || login == nil {
		t.Errorf("discovery down: login = %v, err = %v, want the login to go ahead", login, err)
	}

	if login, err := resolveCloudInitLogin(&CloudInitRequest{}, noDrive); err != nil || login != nil {
		t.Errorf("empty request: login = %v, err = %v, want none", login, err)
	}
}
