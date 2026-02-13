package model

// SystemStats 系统统计
type SystemStats struct {
	CPU    *CPUStats    `json:"cpu"`
	Memory *MemoryStats `json:"memory"`
	Disk   *DiskStats   `json:"disk"`
	Network *NetworkStats `json:"network"`
	Process *ProcessStats `json:"process"`
	Uptime  int64        `json:"uptime"`
	Timestamp int64      `json:"timestamp"`
}

// CPUStats CPU统计
type CPUStats struct {
	Percent float64 `json:"percent"`
	Count   int     `json:"count"`
	Model   string  `json:"model"`
}

// MemoryStats 内存统计
type MemoryStats struct {
	Total       uint64  `json:"total"`
	Available   uint64  `json:"available"`
	Used        uint64  `json:"used"`
	UsedPercent float64 `json:"used_percent"`
}

// DiskStats 磁盘统计
type DiskStats struct {
	Total       uint64  `json:"total"`
	Free        uint64  `json:"free"`
	Used        uint64  `json:"used"`
	UsedPercent float64 `json:"used_percent"`
	Path        string  `json:"path"`
}

// NetworkStats 网络统计
type NetworkStats struct {
	BytesSent uint64 `json:"bytes_sent"`
	BytesRecv uint64 `json:"bytes_recv"`
	PacketsSent uint64 `json:"packets_sent"`
	PacketsRecv uint64 `json:"packets_recv"`
}

// ProcessStats 进程统计
type ProcessStats struct {
	PID           int32   `json:"pid"`
	PPID          int32   `json:"ppid"`
	Name          string  `json:"name"`
	Status        string  `json:"status"`
	MemoryPercent float64 `json:"memory_percent"`
	CPUPercent    float64 `json:"cpu_percent"`
	NumThreads    int32   `json:"num_threads"`
	CreateTime    int64   `json:"create_time"`
}