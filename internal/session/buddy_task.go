package session

// buddy_task.go：伙伴开出的普通任务的来源标记。
//
// 与辅助侧栏对话的区别：伙伴任务**就是普通任务**——出现在任务列表、有自己的
// 工作区与项目归属、可被用户直接继续。TaskType 只用于展示来源与筛选，
// 不改变任何执行语义（不当成子任务、不隐藏）。

// BuddyTaskType 是伙伴通过 SendToSession 新建任务的 TaskType 取值。
const BuddyTaskType = "buddy_task"

// IsBuddyTask 报告该会话是否由伙伴开出。
func (sess *Session) IsBuddyTask() bool {
	return sess != nil && sess.TaskType == BuddyTaskType
}

// IsBuddyTask 报告该元数据是否代表伙伴开出的任务。
func (m SessionMeta) IsBuddyTask() bool {
	return m.TaskType == BuddyTaskType
}
