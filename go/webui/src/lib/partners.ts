import { apiRequest } from './api';
import {
  normalizeChatDetail, normalizeChats, normalizeRoomFileContent, normalizeRoomFiles,
  normalizeRoomTask, normalizeRoomTasks,
  type CreatePartnerChatBody, type DispatchResult, type LedgerItem, type Partner, type PartnerChat,
  type PartnerChatDetail, type PartnerChatMessage, type RoomFile, type RoomTask, type RoomTaskStatus,
} from './partners-core';
export * from './partners-core';

export const fetchPartners = () =>
  apiRequest<{ partners: Partner[] }>('/api/v1/partners').then((d) => d.partners || []);
export const dispatchPartner = (body: {
  goal: string; context?: string; partnerId?: string; capability?: string; personaId?: string; stream?: boolean;
}) => apiRequest<DispatchResult>('/api/v1/partners/dispatch', { method: 'POST', body: JSON.stringify(body) });
export const decidePartner = (delegationId: string, decision: 'approve' | 'reject', note?: string, resultHash?: string) =>
  apiRequest<{ delegationId: string; state: string; resultHash?: string }>('/api/v1/partners/decide', {
    method: 'POST',
    body: JSON.stringify({ delegationId, decision, note: note || '', ...(resultHash ? { resultHash } : {}) }),
  });
export const fetchLedger = () =>
  apiRequest<{ items: LedgerItem[] }>('/api/v1/partners/ledger').then((d) => d.items || []);

/* 聊天：单个直达 / 房间。响应一律经 partners-core 归一容错。 */
export const fetchChats = () =>
  apiRequest<unknown>('/api/v1/partners/chats').then((d) => normalizeChats(d));
export const createChat = (body: CreatePartnerChatBody): Promise<PartnerChatDetail> =>
  apiRequest<unknown>('/api/v1/partners/chats', { method: 'POST', body: JSON.stringify(body) })
    .then((d) => normalizeChatDetail(d));
export const fetchChat = (id: string): Promise<PartnerChatDetail> =>
  apiRequest<unknown>(`/api/v1/partners/chats/${encodeURIComponent(id)}`)
    .then((d) => normalizeChatDetail(d));
export const sendChatMessage = (id: string, content: string, personaId?: string): Promise<PartnerChatDetail> =>
  apiRequest<unknown>(`/api/v1/partners/chats/${encodeURIComponent(id)}/messages`, {
    method: 'POST',
    body: JSON.stringify({ content, ...(personaId ? { personaId } : {}) }),
  }).then((d) => normalizeChatDetail(d));

/* 房间：换主 / 看板 / 工作区。契约并行落地，响应形状容错：
   任务类接口可能回 {task}、{tasks}，run 还可能顺带回消息流。 */
const roomPath = (id: string) => `/api/v1/partners/chats/${encodeURIComponent(id)}`;
export const setRoomLead = (id: string, leadId: string): Promise<PartnerChat | null> =>
  apiRequest<unknown>(`${roomPath(id)}/lead`, { method: 'POST', body: JSON.stringify({ leadId }) })
    .then((d) => normalizeChatDetail(d).chat);

export type RoomTaskResult = {
  task: RoomTask | null; tasks: RoomTask[]; messages: PartnerChatMessage[]; chat: PartnerChat | null;
};
function roomTaskResult(raw: unknown): RoomTaskResult {
  const detail = normalizeChatDetail(raw);
  const tasks = normalizeRoomTasks(raw);
  const single = (raw && typeof raw === 'object' && 'task' in raw)
    ? normalizeRoomTask((raw as { task?: unknown }).task) : null;
  return { task: single || tasks[0] || null, tasks, messages: detail.messages, chat: detail.chat };
}
export const fetchRoomTasks = (id: string): Promise<RoomTask[]> =>
  apiRequest<unknown>(`${roomPath(id)}/tasks`).then((d) => normalizeRoomTasks(d));
export const createRoomTask = (id: string, body: { title: string; assigneeId?: string; detail?: string }): Promise<RoomTaskResult> =>
  apiRequest<unknown>(`${roomPath(id)}/tasks`, { method: 'POST', body: JSON.stringify(body) })
    .then(roomTaskResult);
export const runRoomTask = (id: string, taskId: string): Promise<RoomTaskResult> =>
  apiRequest<unknown>(`${roomPath(id)}/tasks/${encodeURIComponent(taskId)}/run`, { method: 'POST', body: '{}' })
    .then(roomTaskResult);
export const updateRoomTask = (id: string, taskId: string, body: { status?: RoomTaskStatus; assigneeId?: string }): Promise<RoomTaskResult> =>
  apiRequest<unknown>(`${roomPath(id)}/tasks/${encodeURIComponent(taskId)}`, { method: 'POST', body: JSON.stringify(body) })
    .then(roomTaskResult);

export const fetchRoomWorkspace = (id: string): Promise<RoomFile[]> =>
  apiRequest<unknown>(`${roomPath(id)}/workspace`).then((d) => normalizeRoomFiles(d));
export const fetchRoomFile = (id: string, name: string): Promise<{ name: string; content: string }> =>
  apiRequest<unknown>(`${roomPath(id)}/workspace/file?name=${encodeURIComponent(name)}`)
    .then((d) => normalizeRoomFileContent(d, name));
