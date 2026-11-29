// Package mermaid 是一个纯 Go、零 CGO 的 Mermaid 图表渲染引擎。
//
// 它把 Mermaid 源码解析为内部 AST，完成分层/时间轴/实体关系等排版后，
// 输出标准 SVG 字符串，可直接交给 MyGo 的 ui.ParseSVG 矢量渲染。
//
// 支持的类型：
//
//	flowchart/graph  —— Sugiyama 分层布局、子图、样式类、& 多节点、嵌套 subgraph
//	sequenceDiagram  —— 参与者、消息、Note、激活条、autonumber、loop/alt/opt/par 等分组
//	classDiagram     —— 类成员、继承/实现/组合/聚合/关联/依赖、基数与便签
//	stateDiagram(-v2)—— 起止伪状态、复合状态、choice/fork/join、迁移标签
//	erDiagram        —— 实体属性、PK/FK/UK、鸦爪基数记号
//	pie              —— showData 与图例
//	gantt            —— section、日期格式、after 依赖、里程碑、周末排除
//
// 未实现的图表类型返回 ErrUnsupportedChartType，调用方可据此降级为代码块。
package mermaid
