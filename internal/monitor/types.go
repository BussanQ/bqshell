// Package monitor samples the local host or the Linux host behind one SSH
// connection. All byte counters use bytes, rates use bytes/second, and CPU
// values are percentages. The first sample establishes baselines for rates.
package monitor

// Snapshot is an independent point-in-time view. Timestamp is Unix milliseconds
// on the client, Uptime is seconds on the target. Load is for 1, 5, 15 minutes.
type Snapshot struct {
	Timestamp    int64       `json:"timestamp"`
	Host         string      `json:"host"`
	OS           string      `json:"os"`
	Kernel       string      `json:"kernel"`
	Arch         string      `json:"arch"`
	Uptime       uint64      `json:"uptime"`
	CPUModel     string      `json:"cpuModel"`
	Cores        int         `json:"cores"`
	CPU          float64     `json:"cpu"`
	CPUByCore    []float64   `json:"cpuByCore"`
	Load         [3]float64  `json:"load"`
	Memory       Capacity    `json:"memory"`
	Swap         Capacity    `json:"swap"`
	Disks        []Disk      `json:"disks"`
	Network      []Interface `json:"network"`
	IO           []DiskIO    `json:"io"`
	ProcessCount int         `json:"processCount"`
	Processes    []Process   `json:"processes"`
	Warnings     []string    `json:"warnings"`
}

type Capacity struct {
	Total     uint64 `json:"total"`
	Used      uint64 `json:"used"`
	Available uint64 `json:"available"`
}

type Disk struct {
	Device string `json:"device"`
	Mount  string `json:"mount"`
	FS     string `json:"fs"`
	Capacity
}

type Interface struct {
	Name   string  `json:"name"`
	RX     uint64  `json:"rx"`
	TX     uint64  `json:"tx"`
	RXRate float64 `json:"rxRate"`
	TXRate float64 `json:"txRate"`
}

type DiskIO struct {
	Name      string  `json:"name"`
	Read      uint64  `json:"read"`
	Write     uint64  `json:"write"`
	ReadRate  float64 `json:"readRate"`
	WriteRate float64 `json:"writeRate"`
}

// Process intentionally excludes command-line arguments and environment.
// Memory is resident set size. CPU may exceed 100 for multithreaded processes.
type Process struct {
	PID     int     `json:"pid"`
	PPID    int     `json:"ppid"`
	StartID string  `json:"startId"` // opaque identity for Signal, empty if unavailable
	User    string  `json:"user"`
	Name    string  `json:"name"`
	State   string  `json:"state"`
	CPU     float64 `json:"cpu"`
	Memory  uint64  `json:"memory"`
}

// Socket describes an existing local TCP or UDP socket. PID can be zero
// when the OS does not disclose the owner to the current account.
type Socket struct {
	Protocol string `json:"protocol"`
	State    string `json:"state"`
	Local    string `json:"local"`
	Remote   string `json:"remote"`
	PID      int    `json:"pid"`
	Process  string `json:"process"`
}
