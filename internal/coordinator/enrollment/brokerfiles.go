package enrollment

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// The file names deploy/mosquitto/generate-credentials.sh reads and writes.
const (
	passwdFileName       = "passwd"
	aclBaseFileName      = "acl.conf"
	aclGeneratedFileName = "acl.generated.conf"
	aclMigrationMarker   = ".acl-explicit-agents-v1"
)

// File modes the coordinator writes. The broker reads both through the
// group the config directory hands down (see deploy/README.md).
const (
	passwdFileMode       fs.FileMode = 0o640
	aclGeneratedFileMode fs.FileMode = 0o644
)

// ErrBrokerFilesUnavailable wraps every reason the coordinator cannot
// manage built-in broker logins.
var ErrBrokerFilesUnavailable = errors.New("enrollment: broker login files unavailable")

// BrokerFiles writes the built-in broker's password file and generated
// access list in one directory.
type BrokerFiles struct {
	dir string
	mu  sync.Mutex
}

// NewBrokerFiles returns a BrokerFiles over dir. An empty dir is allowed
// and reported by [BrokerFiles.Check].
func NewBrokerFiles(dir string) *BrokerFiles { return &BrokerFiles{dir: dir} }

func (b *BrokerFiles) path(name string) string { return filepath.Join(b.dir, name) }

// brokerFilesError carries an operator-facing message and matches
// [ErrBrokerFilesUnavailable].
type brokerFilesError struct{ msg string }

func (e *brokerFilesError) Error() string        { return e.msg }
func (e *brokerFilesError) Is(target error) bool { return target == ErrBrokerFilesUnavailable }

func unavailable(format string, args ...any) error {
	return &brokerFilesError{msg: fmt.Sprintf(format, args...)}
}

// Check reports why the coordinator cannot write broker logins, or nil.
func (b *BrokerFiles) Check() error {
	if b.dir == "" {
		return unavailable("The coordinator cannot manage broker logins: SHOWMESH_BROKER_CONFIG_DIR is not set. Set it and restart the coordinator.")
	}
	for _, name := range []string{passwdFileName, aclBaseFileName} {
		f, err := os.Open(b.path(name))
		if err != nil {
			return unavailable("The coordinator cannot read %s. Run deploy/mosquitto/generate-credentials.sh, then check its owner and mode.", b.path(name))
		}
		_ = f.Close()
	}
	if _, err := os.Stat(b.path(aclMigrationMarker)); err != nil {
		return unavailable("The broker access list in %s is not migrated. Run deploy/mosquitto/generate-credentials.sh --migrate-existing.", b.dir)
	}
	probe, err := os.CreateTemp(b.dir, ".showmesh-write-check-")
	if err != nil {
		return unavailable("The coordinator cannot write to %s. Mount it read-write for the coordinator.", b.dir)
	}
	_ = probe.Close()
	_ = os.Remove(probe.Name())
	return nil
}

// HasUser reports whether the password file has a login named username.
func (b *BrokerFiles) HasUser(username string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	passwd, err := os.ReadFile(b.path(passwdFileName))
	if err != nil {
		return false, unavailable("The coordinator cannot read %s. Check the directory's owner and mode, then try again.", b.path(passwdFileName))
	}
	return passwdHasUser(passwd, username), nil
}

// PasswordMatches reports whether the password file gives username exactly
// password. It is false when username has no login.
func (b *BrokerFiles) PasswordMatches(username, password string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	passwd, err := os.ReadFile(b.path(passwdFileName))
	if err != nil {
		return false, unavailable("The coordinator cannot read %s. Check the directory's owner and mode, then try again.", b.path(passwdFileName))
	}
	return passwdAccepts(passwd, username, password), nil
}

// Provision gives username a fresh password, rebuilds the generated access
// list, and returns the password and a function that puts both files back
// the way they were. Provisioning integration makes that login the
// coordinator's own, so a node's block under that name is dropped.
func (b *BrokerFiles) Provision(username string) (password string, undo func() error, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if err := b.Check(); err != nil {
		return "", nil, err
	}
	oldPasswd, err := os.ReadFile(b.path(passwdFileName))
	if err != nil {
		return "", nil, unavailable("The coordinator cannot read %s. Check the directory's owner and mode, then try again.", b.path(passwdFileName))
	}
	base, err := os.ReadFile(b.path(aclBaseFileName))
	if err != nil {
		return "", nil, unavailable("The coordinator cannot read %s. Check the directory's owner and mode, then try again.", b.path(aclBaseFileName))
	}
	oldACL, aclErr := os.ReadFile(b.path(aclGeneratedFileName))
	hadACL := aclErr == nil
	if aclErr != nil && !errors.Is(aclErr, fs.ErrNotExist) {
		return "", nil, unavailable("The coordinator cannot read %s. Check the directory's owner and mode, then try again.", b.path(aclGeneratedFileName))
	}

	password, err = randomBrokerPassword()
	if err != nil {
		return "", nil, err
	}
	entry, err := passwdEntry(username, password)
	if err != nil {
		return "", nil, err
	}
	newPasswd := upsertPasswdEntry(oldPasswd, username, entry)
	newACL, err := renderACL(base, newPasswd, username != integrationUsername && hasIntegrationNodeBlock(oldACL))
	if err != nil {
		return "", nil, err
	}

	if err := writeFileAtomic(b.dir, passwdFileName, newPasswd, passwdFileMode); err != nil {
		return "", nil, err
	}
	if err := writeFileAtomic(b.dir, aclGeneratedFileName, newACL, aclGeneratedFileMode); err != nil {
		restoreErr := writeFileAtomic(b.dir, passwdFileName, oldPasswd, passwdFileMode)
		return "", nil, errors.Join(err, restoreErr)
	}

	undo = func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		errPasswd := writeFileAtomic(b.dir, passwdFileName, oldPasswd, passwdFileMode)
		var errACL error
		if hadACL {
			errACL = writeFileAtomic(b.dir, aclGeneratedFileName, oldACL, aclGeneratedFileMode)
		} else if rmErr := os.Remove(b.path(aclGeneratedFileName)); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			errACL = rmErr
		}
		return errors.Join(errPasswd, errACL)
	}
	return password, undo, nil
}

// Remove drops username's login, rebuilds the generated access list, and
// returns a function that puts both files back. Fixed roles are refused.
func (b *BrokerFiles) Remove(username string) (undo func() error, err error) {
	if reservedBrokerUsernames[username] {
		return nil, unavailable("%q is one of the broker's own logins and cannot be removed.", username)
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	if err := b.Check(); err != nil {
		return nil, err
	}
	read := func(name string) ([]byte, error) {
		data, err := os.ReadFile(b.path(name))
		if err != nil && (name != aclGeneratedFileName || !errors.Is(err, fs.ErrNotExist)) {
			return nil, unavailable("The coordinator cannot read %s. Check the directory's owner and mode, then try again.", b.path(name))
		}
		return data, nil
	}
	oldPasswd, err := read(passwdFileName)
	if err != nil {
		return nil, err
	}
	base, err := read(aclBaseFileName)
	if err != nil {
		return nil, err
	}
	oldACL, err := read(aclGeneratedFileName)
	if err != nil {
		return nil, err
	}
	newPasswd := removePasswdEntry(oldPasswd, username)
	newACL, err := renderACL(base, newPasswd, hasIntegrationNodeBlock(oldACL))
	if err != nil {
		return nil, err
	}

	restore := func() error {
		errPasswd := writeFileAtomic(b.dir, passwdFileName, oldPasswd, passwdFileMode)
		var errACL error
		if oldACL != nil {
			errACL = writeFileAtomic(b.dir, aclGeneratedFileName, oldACL, aclGeneratedFileMode)
		} else if rmErr := os.Remove(b.path(aclGeneratedFileName)); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			errACL = rmErr
		}
		return errors.Join(errPasswd, errACL)
	}
	fail := func(cause error) error {
		return b.failedRemove(username, oldPasswd, cause, restore())
	}
	if err := writeFileAtomic(b.dir, passwdFileName, newPasswd, passwdFileMode); err != nil {
		return nil, fail(err)
	}
	if err := writeFileAtomic(b.dir, aclGeneratedFileName, newACL, aclGeneratedFileMode); err != nil {
		return nil, fail(err)
	}
	return func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		return restore()
	}, nil
}

// failedRemove reports a failed removal, marking it
// [ErrBrokerLoginNotRestored] when username's login is gone and stayed gone.
func (b *BrokerFiles) failedRemove(username string, oldPasswd []byte, cause, restoreErr error) error {
	if restoreErr == nil {
		return cause
	}
	now, err := os.ReadFile(b.path(passwdFileName))
	if passwdHasUser(oldPasswd, username) && (err != nil || !passwdHasUser(now, username)) {
		return errors.Join(ErrBrokerLoginNotRestored, cause, restoreErr)
	}
	return errors.Join(cause, restoreErr)
}

// randomBrokerPassword matches the scripts' random_password: 24 random
// bytes, base64 with + and / replaced by - and _.
func randomBrokerPassword() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("enrollment: generate broker password: %w", err)
	}
	return base64.URLEncoding.EncodeToString(raw), nil
}

// writeFileAtomic writes data to a temporary file in dir and renames it
// over name, so a reader sees the old file or the new one, never a mix.
func writeFileAtomic(dir, name string, data []byte, mode fs.FileMode) error {
	tmp, err := os.CreateTemp(dir, "."+name+".tmp-")
	if err != nil {
		return unavailable("The coordinator cannot write to %s. Mount it read-write for the coordinator.", dir)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	fail := func(what string, err error) error {
		_ = tmp.Close()
		cleanup()
		return unavailable("The coordinator could not %s %s: %v. Check its owner, mode and free space.", what, filepath.Join(dir, name), withoutTempName(err))
	}
	if _, err := tmp.Write(data); err != nil {
		return fail("write", err)
	}
	if err := tmp.Chmod(mode); err != nil {
		return fail("set the mode of", err)
	}
	if err := tmp.Sync(); err != nil {
		return fail("write", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return unavailable("The coordinator could not write %s: %v. Check its owner, mode and free space.", filepath.Join(dir, name), withoutTempName(err))
	}
	if err := os.Rename(tmpName, filepath.Join(dir, name)); err != nil {
		cleanup()
		return unavailable("The coordinator could not replace %s: %v. Check its owner and mode.", filepath.Join(dir, name), withoutTempName(err))
	}
	if err := syncDir(dir); err != nil {
		return unavailable("The coordinator replaced %s but could not flush %s: %v. Check the disk, then try again.", filepath.Join(dir, name), dir, err)
	}
	return nil
}

// withoutTempName drops the random temporary file name from a file error, so
// the same cause always reads the same.
func withoutTempName(err error) error {
	var path *fs.PathError
	var link *os.LinkError
	switch {
	case errors.As(err, &path):
		return path.Err
	case errors.As(err, &link):
		return link.Err
	}
	return err
}

// syncDir flushes dir so a rename into it survives a power loss.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return err
	}
	return d.Close()
}
