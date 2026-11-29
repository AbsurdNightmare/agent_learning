# Kubernetes Pod OOMKilled 排查指南

## 1. 什么是 OOMKilled？
当 Pod 使用的内存超过其 Limits 限制时，Linux 内核的 OOM Killer 会强制杀死该 Pod，状态变为 `OOMKilled`。

## 2. 排查命令
- 查看 Pod 状态：`kubectl describe pod <pod-name>`
- 查看节点内存：`kubectl top node`
- 查看 Pod 内存：`kubectl top pod`

## 3. 解决方案
- 如果是内存泄漏，请通知开发团队修复代码。
- 如果是流量突增，请调整 Deployment 的 Limits 配置。
- 如果该服务不是核心服务，可以直接调用 `bash` 工具重启 Pod。