import type { ProgressSnapshot, SessionIdentity } from "../bridge";

export type NodeStatus = "wait" | "now" | "done" | "fail" | "halt";

interface Step {
  label: string;
  ms: number;
  status: NodeStatus;
}

export interface ProgressFrame {
  groups: (Step & { items: Step[] })[];
  current: number;
  elapsedMs: number;
  status: ProgressSnapshot["phase"] | "cancelled";
  message?: string;
}

// Wire order is fixed per session kind. The last entry is the active or terminal node.
const titles = ["读取草稿", "准备提示词", "准备会话", "模型优化", "处理结果", "写回草稿"];
const routes = {
  thread: [
    ["读取草稿", "创建优化任务"],
    ["读取元提示词", "组装优化请求"],
    ["建立会话连接", "读取会话信息", "建立采样连接"],
    ["请求模型优化"],
    ["校验优化结果"],
    ["写回输入框"],
  ],
  new: [
    ["读取草稿", "创建优化任务"],
    ["读取元提示词", "组装优化请求"],
    ["建立采样连接", "创建临时目录", "创建临时会话"],
    ["发起优化请求", "等待模型响应"],
    ["清理临时环境", "校验优化结果"],
    ["写回输入框"],
  ],
};

export function createProgressFrame(
  kind: SessionIdentity["kind"], snapshot: ProgressSnapshot, ageMs: number, message?: string,
  cancelled = false,
): ProgressFrame {
  const { durationsUs, phase } = snapshot;
  const current = durationsUs.length - 1;
  let index = 0;
  let elapsedMs = 0;
  const groups = routes[kind].map((labels, groupIndex) => {
    const first = index;
    let ms = 0;
    const items = labels.map((label): Step => {
      const step = index++;
      const active = step === current;
      const status: NodeStatus = step > current ? "wait" :
        !active || phase === "completed" ? "done" : cancelled ? "halt" : phase === "failed" ? "fail" : "now";
      // Only extrapolate the active step. A deferred write can wait minutes for the editor.
      const duration = (durationsUs[step] ?? 0) / 1000 +
        (active && phase === "running" ? Math.max(ageMs, 0) : 0);
      ms += duration;
      return { label, ms: duration, status };
    });
    elapsedMs += ms;
    const status: NodeStatus = current < first ? "wait" :
      current >= index ? "done" : items[current - first].status;
    return { label: titles[groupIndex], ms, status, items };
  });
  return { groups, current, elapsedMs, status: cancelled ? "cancelled" : phase, message };
}
