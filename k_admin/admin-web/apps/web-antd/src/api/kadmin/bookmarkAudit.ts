/**
 * 书签审核 API（R1：审核工作台的书签域）。
 *
 * 书签的字段、状态和处置副作用与文件不同，因此使用独立的行类型；
 * 列表分页壳仍与文件/电子书审核一致（items/total/page/pageSize）。
 *
 * - GET  /api/exam-file-audit/bookmark/pending     待审书签（status=0）
 * - GET  /api/exam-file-audit/bookmark/reported    被举报书签（status=3 + 最新 pending 举报）
 * - POST /api/exam-file-audit/bookmark/approve     { bookmarkIds } 多选/单条通过（0→1）
 * - POST /api/exam-file-audit/bookmark/approve-user { userId } 该用户全部待审通过
 * - POST /api/exam-file-audit/bookmark/reject      { bookmarkId, reason } 待审拒绝（0→2）
 * - POST /api/exam-file-audit/bookmark/audit       { bookmarkId, decision, reason, banUser? }
 *        approve=举报不属实恢复上架；reject=举报属实下架，可同时封禁上传者
 */
import type { FileAuditPageResult } from './fileAudit';

import { request } from './client';

export type AuditDecision = 'approve' | 'reject';

export interface AuditBookmark {
  kind: 'bookmark';
  bookmarkId: number;
  userId: number;
  userName: string;
  title: string;
  url: string;
  description: string;
  coverImage: string;
  subject: string;
  resourceType: string;
  collection: string;
  /** 0 待审核 / 1 已通过 / 2 未通过或已下架 / 3 被举报待复审 */
  status: number;
  createBy: string;
  createTime: string;
  updateBy: string;
  updateTime: string;
  remark: string;
}

export interface ReportedAuditBookmark extends AuditBookmark {
  reportId: number;
  reportReason: string;
  reportResult: string;
  reportRemark: string;
  reporterId: number;
  reporterName: string;
  reportTime: string;
  reportUpdateBy: string;
  reportUpdateTime: string;
}

export interface BookmarkPendingFilters {
  page: number;
  pageSize: number;
  /** 标题、网址、描述关键词 */
  keyword?: string;
  /** 上传用户：支持用户 ID 或用户名（模糊） */
  user?: string;
  /** 资源类型：course/blog/paper/tool/entertainment/other */
  resourceType?: string;
}

export interface BookmarkReportedFilters {
  page: number;
  pageSize: number;
  /** 标题、网址或举报原因关键词 */
  keyword?: string;
}

function queryString(filters: object) {
  const params = new URLSearchParams();
  Object.entries(filters).forEach(([key, value]) => {
    if (value !== undefined && value !== '') {
      params.set(key, String(value));
    }
  });
  const query = params.toString();
  return query ? `?${query}` : '';
}

/** 待审核书签队列（status=0）。 */
export function fetchPendingBookmarks(
  filters: BookmarkPendingFilters,
): Promise<FileAuditPageResult<AuditBookmark>> {
  return request<FileAuditPageResult<AuditBookmark>>(
    `/api/exam-file-audit/bookmark/pending${queryString(filters)}`,
  );
}

/** 被举报书签复审队列（status=3，联查最新待处理举报单）。 */
export function fetchReportedBookmarks(
  filters: BookmarkReportedFilters,
): Promise<FileAuditPageResult<ReportedAuditBookmark>> {
  return request<FileAuditPageResult<ReportedAuditBookmark>>(
    `/api/exam-file-audit/bookmark/reported${queryString(filters)}`,
  );
}

/** 多选或单条通过待审书签（仅 status=0 生效，返回实际迁移条数）。 */
export function approveBookmarks(
  bookmarkIds: number[],
): Promise<{ approved: number }> {
  return request<{ approved: number }>(
    '/api/exam-file-audit/bookmark/approve',
    {
      body: JSON.stringify({ bookmarkIds }),
      method: 'POST',
    },
  );
}

/** 某个上传用户的全部待审书签一键通过。 */
export function approveUserBookmarks(
  userId: number,
): Promise<{ approved: number }> {
  return request<{ approved: number }>(
    '/api/exam-file-audit/bookmark/approve-user',
    {
      body: JSON.stringify({ userId }),
      method: 'POST',
    },
  );
}

/** 查询某用户当前待审书签数（后端按 userId 精确过滤，用于二次确认文案）。 */
export async function countPendingBookmarksByUser(
  userId: number,
): Promise<number> {
  const result = await request<FileAuditPageResult<AuditBookmark>>(
    `/api/exam-file-audit/bookmark/pending${queryString({ page: 1, pageSize: 1, userId })}`,
  );
  return result.total;
}

/** 待审书签拒绝（status 0→2），原因必填并随 type-4 通知返回给上传用户。 */
export function rejectPendingBookmark(input: {
  bookmarkId: number;
  reason: string;
}): Promise<void> {
  return request<unknown>('/api/exam-file-audit/bookmark/reject', {
    body: JSON.stringify(input),
    method: 'POST',
  }).then(() => undefined);
}

/**
 * 被举报书签复审：approve=不属实恢复上架，reject=属实下架。
 * banUser 仅随 reject 生效；后端复用 G-1 封禁，并结清该书签全部 pending 举报。
 */
export function auditReportedBookmark(input: {
  bookmarkId: number;
  decision: AuditDecision;
  reason: string;
  banUser?: boolean;
}): Promise<void> {
  return request<unknown>('/api/exam-file-audit/bookmark/audit', {
    body: JSON.stringify(input),
    method: 'POST',
  }).then(() => undefined);
}

/**
 * 仅允许 http/https 书签出现在可点击链接中，避免用户提交的 javascript:、
 * data: 等 URL 借管理端详情页执行；原始 URL 仍作为文本展示供审核员查看。
 */
export function safeBookmarkURL(url?: null | string): string | undefined {
  const value = url?.trim();
  if (!value) return undefined;
  try {
    const parsed = new URL(value);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:'
      ? value
      : undefined;
  } catch {
    return undefined;
  }
}
