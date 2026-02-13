package service

import (
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/host"
	"github.com/shirou/gopsutil/v3/mem"
	"github.com/shirou/gopsutil/v3/process"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
)

// SystemService 系统监控服务
type SystemService struct {
	pid int32
}

// NewSystemService 创建系统监控服务
func NewSystemService() *SystemService {
	return &SystemService{
		pid: int32(os.Getpid()),
	}
}

// GetSystemStats 获取系统统计信息
func (s *SystemService) GetSystemStats() (*model.SystemStats, error) {
	stats := &model.SystemStats{
		Timestamp: time.Now().Unix(),
	}

	// 获取系统启动时间
	bootTime, err := host.BootTime()
	if err == nil {
		stats.Uptime = time.Now().Unix() - int64(bootTime)
	}

	// 获取CPU信息
	cpuPercent, err := cpu.Percent(time.Second, false)
	if err == nil && len(cpuPercent) > 0 {
		cpuInfo, err := cpu.Info()
		if err == nil && len(cpuInfo) > 0 {
			stats.CPU = &model.CPUStats{
				Percent: cpuPercent[0],
				Count:   len(cpuInfo),
				Model:   cpuInfo[0].ModelName,
			}
		} else {
			stats.CPU = &model.CPUStats{
				Percent: cpuPercent[0],
				Count:   runtime.NumCPU(),
			}
		}
	}

	// 获取内存信息
	vmStat, err := mem.VirtualMemory()
	if err == nil {
		stats.Memory = &model.MemoryStats{
			Total:       vmStat.Total,
			Available:   vmStat.Available,
			Used:        vmStat.Used,
			UsedPercent: vmStat.UsedPercent,
		}
	}

	// 获取磁盘信息
	diskStat, err := disk.Usage("/")
	if err == nil {
		stats.Disk = &model.DiskStats{
			Total:       diskStat.Total,
			Free:        diskStat.Free,
			Used:        diskStat.Used,
			UsedPercent: diskStat.UsedPercent,
			Path:        "/",
		}
	}

	// 获取当前进程信息
	proc, err := process.NewProcess(s.pid)
	if err == nil {
		// 获取进程状态
		status, err := proc.Status()
		var statusStr string
		if err == nil && len(status) > 0 {
			statusStr = status[0]
		} else {
			statusStr = "unknown"
		}

		// 获取内存使用率
		memInfo, err := proc.MemoryInfo()
		var memPercent float64
		if err == nil && stats.Memory != nil {
			memPercent = float64(memInfo.RSS) / float64(stats.Memory.Total) * 100
		}

		// 获取CPU使用率
		cpuPercent, err := proc.CPUPercent()
		if err != nil {
			cpuPercent = 0
		}

		// 获取线程数
		numThreads, err := proc.NumThreads()
		if err != nil {
			numThreads = 0
		}

		// 获取父进程ID
		ppid, err := proc.Ppid()
		if err != nil {
			ppid = 0
		}

		// 获取进程名
		name, err := proc.Name()
		if err != nil {
			name = "unknown"
		}

		// 获取创建时间
		createTime, err := proc.CreateTime()
		if err != nil {
			createTime = 0
		}

		stats.Process = &model.ProcessStats{
			PID:           s.pid,
			PPID:          ppid,
			Name:          name,
			Status:        statusStr,
			MemoryPercent: memPercent,
			CPUPercent:    cpuPercent,
			NumThreads:    numThreads,
			CreateTime:    createTime,
		}
	}

	// 网络统计信息暂时不实现，因为需要更复杂的逻辑来获取整体网络状态
	// 可以考虑从其他来源获取或使用更专业的网络监控库

	return stats, nil
}

// GetSystemHealth 获取系统健康状态
func (s *SystemService) GetSystemHealth() map[string]interface{} {
	health := make(map[string]interface{})

	// 获取系统统计
	stats, err := s.GetSystemStats()
	if err != nil {
		health["status"] = "error"
		health["error"] = err.Error()
		return health
	}

	// 计算健康状态
	health["status"] = "ok"

	if stats.CPU != nil {
		health["cpu"] = map[string]interface{}{
			"percent": stats.CPU.Percent,
			"healthy": stats.CPU.Percent < 80, // CPU使用率低于80%认为健康
		}
	}

	if stats.Memory != nil {
		health["memory"] = map[string]interface{}{
			"used_percent": stats.Memory.UsedPercent,
			"healthy":      stats.Memory.UsedPercent < 80, // 内存使用率低于80%认为健康
		}
	}

	if stats.Disk != nil {
		health["disk"] = map[string]interface{}{
			"used_percent": stats.Disk.UsedPercent,
			"healthy":      stats.Disk.UsedPercent < 90, // 磁盘使用率低于90%认为健康
		}
	}

	health["timestamp"] = stats.Timestamp

	return health
}

// ValidateSystemResource 检查系统资源是否充足
func (s *SystemService) ValidateSystemResource() error {
	stats, err := s.GetSystemStats()
	if err != nil {
		return fmt.Errorf("failed to get system stats: %w", err)
	}

	var issues []string

	if stats.CPU != nil && stats.CPU.Percent > 90 {
		issues = append(issues, fmt.Sprintf("CPU usage is high: %.2f%%", stats.CPU.Percent))
	}

	if stats.Memory != nil && stats.Memory.UsedPercent > 90 {
		issues = append(issues, fmt.Sprintf("Memory usage is high: %.2f%%", stats.Memory.UsedPercent))
	}

	if stats.Disk != nil && stats.Disk.UsedPercent > 95 {
		issues = append(issues, fmt.Sprintf("Disk usage is high: %.2f%%", stats.Disk.UsedPercent))
	}

	if len(issues) > 0 {
		return fmt.Errorf("system resource issues detected: %s", fmt.Sprintf("%v", issues))
	}

	return nil
}