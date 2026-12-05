package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const (
	StatusUploading        = "uploading"
	StatusRunning          = "running"
	StatusCompletedPending = "completed_pending"
	StatusDownloading      = "downloading"
	StatusCompletedCleaned = "completed_cleaned"
	StatusCompletedKept    = "completed_kept"
	StatusFailed           = "failed"
	StatusStopped          = "stopped"
)

const (
	TransferDownloadAndClean = "download_and_clean"
	TransferLogsOnly         = "logs_only"
	TransferDownloadKeep     = "download_keep"
)

// SelectedStudy records a study selected by the user for execution.
type SelectedStudy struct {
	Tag  string `json:"tag"`
	Name string `json:"name"`
}

// Job represents a single locally-tracked remote COMSOL simulation job.
type Job struct {
	ID               string          `json:"id"`
	ProfileID        string          `json:"profileId"`
	Host             string          `json:"host"`
	UserName         string          `json:"userName"`
	Note             string          `json:"note"`
	ModelName        string          `json:"modelName"`
	LocalMphPath     string          `json:"localMphPath"`
	LocalMphSize     int64           `json:"localMphSize"`
	LocalOutputDir   string          `json:"localOutputDir"`
	LocalJobDir      string          `json:"localJobDir"`
	RemoteJobDir     string          `json:"remoteJobDir"`
	RemoteInputPath  string          `json:"remoteInputPath"`
	RemoteOutputPath string          `json:"remoteOutputPath"`
	Studies          []SelectedStudy `json:"studies"`
	NP               int             `json:"np"`
	ExtraArgs        string          `json:"extraArgs"`
	TransferMode     string          `json:"transferMode"`
	Status           string          `json:"status"`
	StatusDetail     string          `json:"statusDetail"`
	ExitCode         int             `json:"exitCode"`
	RemotePID        int             `json:"remotePid"`
	CurrentStudy     string          `json:"currentStudy"`
	StudyIndex       int             `json:"studyIndex"`
	StudyTotal       int             `json:"studyTotal"`
	ErrorSummary     string          `json:"errorSummary"`
	RemoteDiskBytes  int64           `json:"remoteDiskBytes"`
	OutputFileBytes  int64           `json:"outputFileBytes"`
	CleanedRemote    bool            `json:"cleanedRemote"`
	ComsolVersion    string          `json:"comsolVersion"`
	FullCommand      string          `json:"fullCommand"`
	CreatedAt        string          `json:"createdAt"`
	StartedAt        string          `json:"startedAt"`
	FinishedAt       string          `json:"finishedAt"`
	UpdatedAt        string          `json:"updatedAt"`
}

// Store wraps local SQLite persistence for job history.
type Store struct {
	db *sql.DB
}

// Open initializes the SQLite database inside dataDir.
func Open(dataDir string) (*Store, error) {
	dbPath := filepath.Join(dataDir, "jobs.db")
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", filepath.ToSlash(dbPath))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite serial writer safety

	if err := initSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func initSchema(db *sql.DB) error {
	const ddl = `
CREATE TABLE IF NOT EXISTS jobs (
	id TEXT PRIMARY KEY,
	profile_id TEXT NOT NULL DEFAULT '',
	host TEXT NOT NULL DEFAULT '',
	user_name TEXT NOT NULL DEFAULT '',
	note TEXT NOT NULL DEFAULT '',
	model_name TEXT NOT NULL DEFAULT '',
	local_mph_path TEXT NOT NULL DEFAULT '',
	local_mph_size INTEGER NOT NULL DEFAULT 0,
	local_output_dir TEXT NOT NULL DEFAULT '',
	local_job_dir TEXT NOT NULL DEFAULT '',
	remote_job_dir TEXT NOT NULL DEFAULT '',
	remote_input_path TEXT NOT NULL DEFAULT '',
	remote_output_path TEXT NOT NULL DEFAULT '',
	studies_json TEXT NOT NULL DEFAULT '[]',
	np INTEGER NOT NULL DEFAULT 0,
	extra_args TEXT NOT NULL DEFAULT '',
	transfer_mode TEXT NOT NULL DEFAULT 'download_and_clean',
	status TEXT NOT NULL DEFAULT 'uploading',
	status_detail TEXT NOT NULL DEFAULT '',
	exit_code INTEGER NOT NULL DEFAULT 0,
	remote_pid INTEGER NOT NULL DEFAULT 0,
	current_study TEXT NOT NULL DEFAULT '',
	study_index INTEGER NOT NULL DEFAULT 0,
	study_total INTEGER NOT NULL DEFAULT 0,
	error_summary TEXT NOT NULL DEFAULT '',
	remote_disk_bytes INTEGER NOT NULL DEFAULT 0,
	output_file_bytes INTEGER NOT NULL DEFAULT 0,
	cleaned_remote INTEGER NOT NULL DEFAULT 0,
	comsol_version TEXT NOT NULL DEFAULT '',
	full_command TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL DEFAULT '',
	finished_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_jobs_created_at ON jobs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_jobs_status ON jobs(status);
`
	_, err := db.Exec(ddl)
	return err
}

// Upsert inserts or updates a Job record.
func (s *Store) Upsert(j *Job) error {
	now := time.Now().Format(time.RFC3339)
	if j.CreatedAt == "" {
		j.CreatedAt = now
	}
	j.UpdatedAt = now
	if j.Studies == nil {
		j.Studies = []SelectedStudy{}
	}
	studiesBytes, err := json.Marshal(j.Studies)
	if err != nil {
		return err
	}
	cleanedInt := 0
	if j.CleanedRemote {
		cleanedInt = 1
	}

	const q = `
INSERT INTO jobs (
	id, profile_id, host, user_name, note, model_name,
	local_mph_path, local_mph_size, local_output_dir, local_job_dir,
	remote_job_dir, remote_input_path, remote_output_path,
	studies_json, np, extra_args, transfer_mode,
	status, status_detail, exit_code, remote_pid,
	current_study, study_index, study_total,
	error_summary, remote_disk_bytes, output_file_bytes, cleaned_remote,
	comsol_version, full_command, created_at, started_at, finished_at, updated_at
) VALUES (
	?, ?, ?, ?, ?, ?,
	?, ?, ?, ?,
	?, ?, ?,
	?, ?, ?, ?,
	?, ?, ?, ?,
	?, ?, ?,
	?, ?, ?, ?,
	?, ?, ?, ?, ?, ?
) ON CONFLICT(id) DO UPDATE SET
	profile_id=excluded.profile_id,
	host=excluded.host,
	user_name=excluded.user_name,
	note=excluded.note,
	model_name=excluded.model_name,
	local_mph_path=excluded.local_mph_path,
	local_mph_size=excluded.local_mph_size,
	local_output_dir=excluded.local_output_dir,
	local_job_dir=excluded.local_job_dir,
	remote_job_dir=excluded.remote_job_dir,
	remote_input_path=excluded.remote_input_path,
	remote_output_path=excluded.remote_output_path,
	studies_json=excluded.studies_json,
	np=excluded.np,
	extra_args=excluded.extra_args,
	transfer_mode=excluded.transfer_mode,
	status=excluded.status,
	status_detail=excluded.status_detail,
	exit_code=excluded.exit_code,
	remote_pid=excluded.remote_pid,
	current_study=excluded.current_study,
	study_index=excluded.study_index,
	study_total=excluded.study_total,
	error_summary=excluded.error_summary,
	remote_disk_bytes=excluded.remote_disk_bytes,
	output_file_bytes=excluded.output_file_bytes,
	cleaned_remote=excluded.cleaned_remote,
	comsol_version=excluded.comsol_version,
	full_command=excluded.full_command,
	started_at=excluded.started_at,
	finished_at=excluded.finished_at,
	updated_at=excluded.updated_at
`
	_, err = s.db.Exec(q,
		j.ID, j.ProfileID, j.Host, j.UserName, j.Note, j.ModelName,
		j.LocalMphPath, j.LocalMphSize, j.LocalOutputDir, j.LocalJobDir,
		j.RemoteJobDir, j.RemoteInputPath, j.RemoteOutputPath,
		string(studiesBytes), j.NP, j.ExtraArgs, j.TransferMode,
		j.Status, j.StatusDetail, j.ExitCode, j.RemotePID,
		j.CurrentStudy, j.StudyIndex, j.StudyTotal,
		j.ErrorSummary, j.RemoteDiskBytes, j.OutputFileBytes, cleanedInt,
		j.ComsolVersion, j.FullCommand, j.CreatedAt, j.StartedAt, j.FinishedAt, j.UpdatedAt,
	)
	return err
}

func (s *Store) Get(id string) (*Job, error) {
	row := s.db.QueryRow(selectColumns+` WHERE id = ?`, id)
	return scanJob(row)
}

func (s *Store) ListAll() ([]Job, error) {
	rows, err := s.db.Query(selectColumns + ` ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, *j)
	}
	if jobs == nil {
		jobs = []Job{}
	}
	return jobs, rows.Err()
}

func (s *Store) ListRunning() ([]Job, error) {
	rows, err := s.db.Query(selectColumns+` WHERE status IN (?, ?) ORDER BY created_at DESC`, StatusRunning, StatusCompletedPending)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, *j)
	}
	if jobs == nil {
		jobs = []Job{}
	}
	return jobs, rows.Err()
}

func (s *Store) Delete(id string) error {
	_, err := s.db.Exec(`DELETE FROM jobs WHERE id = ?`, id)
	return err
}

const selectColumns = `
SELECT
	id, profile_id, host, user_name, note, model_name,
	local_mph_path, local_mph_size, local_output_dir, local_job_dir,
	remote_job_dir, remote_input_path, remote_output_path,
	studies_json, np, extra_args, transfer_mode,
	status, status_detail, exit_code, remote_pid,
	current_study, study_index, study_total,
	error_summary, remote_disk_bytes, output_file_bytes, cleaned_remote,
	comsol_version, full_command, created_at, started_at, finished_at, updated_at
FROM jobs
`

type scannable interface {
	Scan(dest ...any) error
}

func scanJob(r scannable) (*Job, error) {
	var j Job
	var studiesJSON string
	var cleanedInt int
	err := r.Scan(
		&j.ID, &j.ProfileID, &j.Host, &j.UserName, &j.Note, &j.ModelName,
		&j.LocalMphPath, &j.LocalMphSize, &j.LocalOutputDir, &j.LocalJobDir,
		&j.RemoteJobDir, &j.RemoteInputPath, &j.RemoteOutputPath,
		&studiesJSON, &j.NP, &j.ExtraArgs, &j.TransferMode,
		&j.Status, &j.StatusDetail, &j.ExitCode, &j.RemotePID,
		&j.CurrentStudy, &j.StudyIndex, &j.StudyTotal,
		&j.ErrorSummary, &j.RemoteDiskBytes, &j.OutputFileBytes, &cleanedInt,
		&j.ComsolVersion, &j.FullCommand, &j.CreatedAt, &j.StartedAt, &j.FinishedAt, &j.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	j.CleanedRemote = cleanedInt != 0
	if studiesJSON != "" {
		_ = json.Unmarshal([]byte(studiesJSON), &j.Studies)
	}
	if j.Studies == nil {
		j.Studies = []SelectedStudy{}
	}
	return &j, nil
}
