package agentflow

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Store 把每条流程的记录落在 <Root>/<类型>-<编号>/<流程编号>/ 下：
//
//	flow.json        状态、方案、每步摘要（界面读这个）
//	timeline.jsonl   追加写的事件流：谁、何时、做了什么、结果
//	steps/ verify/ plan/ 每一步的提示词、命令、输出、差异与验证输出
type Store struct {
	Root string
}

const LeaseFileName = "lease.json"

var leaseMu sync.Mutex

// Event 是时间线上的一行。
type Event struct {
	At    time.Time `json:"at"`
	Actor string    `json:"actor"` // tool / cli / user
	Event string    `json:"event"`
	// Detail 是一句话说明。
	Detail string `json:"detail,omitempty"`
}

// Dir 返回一条流程的记录目录。
func (s Store) Dir(record Record) string {
	return filepath.Join(s.Root, record.ItemType+"-"+record.ItemID, record.ID)
}

// Abs 返回记录目录里某个文件的完整路径。rel 用斜杠分隔、必须是目录之下的
// 相对路径。
func (s Store) Abs(record Record, rel string) (string, error) {
	dir := s.Dir(record)
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if !strings.HasPrefix(filepath.Clean(path)+string(os.PathSeparator), filepath.Clean(dir)+string(os.PathSeparator)) {
		return "", fmt.Errorf("非法的记录路径：%s", rel)
	}
	return path, nil
}

// Save 写 flow.json：先写临时文件再改名，中断也不会留下写了一半的记录。
func (s Store) Save(record *Record) error {
	if record.ID == "" || record.ItemType == "" || record.ItemID == "" {
		return errors.New("流程记录还没有编号")
	}
	record.Dir = s.Dir(*record)
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(record.Dir, 0o700); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(record.Dir, "flow.json"), data)
}

// Append 往时间线末尾加一行。
func (s Store) Append(record Record, event Event) error {
	if record.Dir == "" {
		record.Dir = s.Dir(record)
	}
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(record.Dir, 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(record.Dir, "timeline.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.Write(append(data, '\n'))
	return err
}

// Timeline 读回一条流程的事件流。
func (s Store) Timeline(record Record) ([]Event, error) {
	data, err := s.Read(record, "timeline.jsonl")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var events []Event
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		var event Event
		if json.Unmarshal(scanner.Bytes(), &event) == nil && event.Event != "" {
			events = append(events, event)
		}
	}
	return events, scanner.Err()
}

// Write 往记录目录里写一个文件，父目录不存在就建。
func (s Store) Write(record Record, rel string, data []byte) error {
	path, err := s.Abs(record, rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(path, data)
}

// SaveLease 保存一条流程的运行租约。租约与 flow.json 分开，心跳更新不会覆盖
// 执行期间刚写入的步骤状态。
func (s Store) SaveLease(record Record, lease Lease) error {
	leaseMu.Lock()
	defer leaseMu.Unlock()
	return s.saveLease(record, lease)
}

// LoadLease 读取一条流程的运行租约。
func (s Store) LoadLease(record Record) (Lease, error) {
	leaseMu.Lock()
	defer leaseMu.Unlock()
	return s.loadLease(record)
}

func (s Store) saveLease(record Record, lease Lease) error {
	return s.Write(record, LeaseFileName, jsonBytes(lease))
}

func (s Store) loadLease(record Record) (Lease, error) {
	data, err := s.Read(record, LeaseFileName)
	if err != nil {
		return Lease{}, err
	}
	var lease Lease
	if err := json.Unmarshal(data, &lease); err != nil {
		return Lease{}, err
	}
	return lease, nil
}

// UpdateLease 在一个进程内以单次临界区读取、修改并保存租约，避免心跳覆盖
// 人工停止标记，也避免关闭租约时又被晚到的心跳写回 active。
func (s Store) UpdateLease(record Record, update func(*Lease)) (Lease, error) {
	leaseMu.Lock()
	defer leaseMu.Unlock()
	lease, err := s.loadLease(record)
	if err != nil {
		return Lease{}, err
	}
	update(&lease)
	if err := s.saveLease(record, lease); err != nil {
		return Lease{}, err
	}
	return lease, nil
}

// RequestLeaseStop 把人工停止请求写入租约。即使进程随后异常退出，恢复扫描器
// 也不会把用户主动停止的流程重新启动。
func (s Store) RequestLeaseStop(record Record) error {
	_, err := s.UpdateLease(record, func(lease *Lease) { lease.StopRequested = true })
	return err
}

// Read 读记录目录里的一个文件。
func (s Store) Read(record Record, rel string) ([]byte, error) {
	path, err := s.Abs(record, rel)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// List 读回全部流程记录，按更新时间从新到旧。
func (s Store) List() ([]Record, error) {
	items, err := os.ReadDir(s.Root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var records []Record
	for _, item := range items {
		if !item.IsDir() {
			continue
		}
		runs, err := os.ReadDir(filepath.Join(s.Root, item.Name()))
		if err != nil {
			continue
		}
		for _, run := range runs {
			if !run.IsDir() {
				continue
			}
			data, err := os.ReadFile(filepath.Join(s.Root, item.Name(), run.Name(), "flow.json"))
			if err != nil {
				continue
			}
			var record Record
			if json.Unmarshal(data, &record) != nil || record.ItemKey == "" || record.ID != run.Name() {
				continue
			}
			record.Dir = filepath.Join(s.Root, item.Name(), run.Name())
			records = append(records, record)
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].UpdatedAt.After(records[j].UpdatedAt) })
	return records, nil
}

func writeFileAtomic(path string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
