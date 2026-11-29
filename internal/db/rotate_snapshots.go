package db

import (
	"database/sql"
	"path/filepath"
	"sort"
)

// SnapshotGlob matches the auto-backup snapshots workers.runAutoBackupOnce
// writes next to the live database.
const SnapshotGlob = "shellyctl.db.snap-*.sqlite"

// SnapshotRotation is the outcome for one snapshot file.
type SnapshotRotation struct {
	Path   string
	Report RotationReport
	Err    error
}

// RotateSnapshots runs RotateSealedColumns on every auto-backup snapshot in
// dataDir. VACUUM INTO copies sealed blobs byte for byte, so without this a
// rotation leaves up to AutoBackupKeep copies of every device credential,
// TOTP seed and the MCP token sealed under the retired key in the same
// volume. Snapshots are opened as they are (no migrations, so an old backup
// is not upgraded behind the operator's back); one that cannot be rotated
// is reported, not fatal.
func RotateSnapshots(dataDir string, open, seal func(string) (string, error), apply bool) ([]SnapshotRotation, error) {
	paths, err := filepath.Glob(filepath.Join(dataDir, SnapshotGlob))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	out := make([]SnapshotRotation, 0, len(paths))
	for _, path := range paths {
		res := SnapshotRotation{Path: path}
		conn, oerr := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
		if oerr != nil {
			res.Err = oerr
		} else {
			res.Report, res.Err = (&DB{sql: conn}).RotateSealedColumns(open, seal, apply)
			_ = conn.Close()
		}
		out = append(out, res)
	}
	return out, nil
}
