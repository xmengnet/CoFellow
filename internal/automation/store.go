package automation

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Store 持久化自动化任务存储管理器
type Store struct {
	mu          sync.RWMutex
	filePath    string
	automations map[string]*Automation
}

// NewStore 创建或从本地磁盘恢复自动化任务存储
func NewStore(filePath string) (*Store, error) {
	s := &Store{
		filePath:    filePath,
		automations: make(map[string]*Automation),
	}

	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := os.Stat(s.filePath); os.IsNotExist(err) {
		return nil
	}

	data, err := os.ReadFile(s.filePath)
	if err != nil {
		return fmt.Errorf("read automations file %s failed: %w", s.filePath, err)
	}

	if len(data) == 0 {
		return nil
	}

	var list []*Automation
	if err := json.Unmarshal(data, &list); err != nil {
		return fmt.Errorf("unmarshal automations failed: %w", err)
	}

	for _, a := range list {
		s.automations[a.ID] = a
	}
	return nil
}

func (s *Store) saveLocked() error {
	dir := filepath.Dir(s.filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("mkdir %s failed: %w", dir, err)
	}

	list := make([]*Automation, 0, len(s.automations))
	for _, a := range s.automations {
		list = append(list, a)
	}

	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal automations failed: %w", err)
	}

	tmpFile, err := os.CreateTemp(dir, ".automations-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file failed: %w", err)
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName)

	if _, err := tmpFile.Write(data); err != nil {
		tmpFile.Close()
		return fmt.Errorf("write temp file failed: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp file failed: %w", err)
	}

	return os.Rename(tmpName, s.filePath)
}

// Add 增加新任务并持久化落盘
func (s *Store) Add(a *Automation) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if a.ID == "" {
		return fmt.Errorf("automation ID cannot be empty")
	}
	s.automations[a.ID] = a
	return s.saveLocked()
}

// Get 根据 ID 获取任务
func (s *Store) Get(id string) (*Automation, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.automations[id]
	return a, ok
}

// Update 更新任务状态并持久化落盘
func (s *Store) Update(a *Automation) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.automations[a.ID] = a
	return s.saveLocked()
}

// Delete 删除指定任务并持久化落盘
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.automations[id]; !ok {
		return fmt.Errorf("automation %q not found", id)
	}
	delete(s.automations, id)
	return s.saveLocked()
}

// List 列出所有任务 (按创建时间升序排列)
func (s *Store) List() []*Automation {
	s.mu.RLock()
	defer s.mu.RUnlock()

	list := make([]*Automation, 0, len(s.automations))
	for _, a := range s.automations {
		list = append(list, a)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt.Before(list[j].CreatedAt)
	})
	return list
}
