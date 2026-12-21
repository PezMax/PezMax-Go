import { beforeEach, describe, expect, it, vi } from 'vitest';

import { request } from './client';
import {
  approveBookmarks,
  approveUserBookmarks,
  auditReportedBookmark,
  countPendingBookmarksByUser,
  fetchPendingBookmarks,
  fetchReportedBookmarks,
  rejectPendingBookmark,
  safeBookmarkURL,
} from './bookmarkAudit';

vi.mock('./client', () => ({
  request: vi.fn(),
}));

const requestMock = vi.mocked(request);

describe('bookmark audit API', () => {
  beforeEach(() => {
    requestMock.mockReset();
  });

  it('loads pending bookmarks with keyword, resource type, user and pagination', async () => {
    requestMock.mockResolvedValueOnce({
      items: [],
      page: 2,
      pageSize: 20,
      total: 0,
    });

    await fetchPendingBookmarks({
      keyword: '高数 书签',
      page: 2,
      pageSize: 20,
      resourceType: 'course',
      user: 'alice',
    });

    expect(requestMock).toHaveBeenCalledTimes(1);
    const [path, init] = requestMock.mock.calls[0] ?? [];
    expect(path).toMatch(/^\/api\/exam-file-audit\/bookmark\/pending\?/);
    const params = new URLSearchParams(path!.split('?')[1]);
    expect(Object.fromEntries(params)).toEqual({
      keyword: '高数 书签',
      page: '2',
      pageSize: '20',
      resourceType: 'course',
      user: 'alice',
    });
    expect(init).toBeUndefined();
  });

  it('omits empty optional filters from pending and reported queries', async () => {
    requestMock.mockResolvedValue({
      items: [],
      page: 1,
      pageSize: 10,
      total: 0,
    });

    await fetchPendingBookmarks({
      keyword: '',
      page: 1,
      pageSize: 10,
      resourceType: undefined,
      user: '',
    });
    await fetchReportedBookmarks({ keyword: '死链', page: 3, pageSize: 50 });

    expect(requestMock).toHaveBeenNthCalledWith(
      1,
      '/api/exam-file-audit/bookmark/pending?page=1&pageSize=10',
    );
    expect(requestMock).toHaveBeenNthCalledWith(
      2,
      '/api/exam-file-audit/bookmark/reported?keyword=%E6%AD%BB%E9%93%BE&page=3&pageSize=50',
    );
  });

  it('uses the nested bookmark mutation endpoints and bookmark payload keys', async () => {
    requestMock.mockResolvedValue({ approved: 2 });

    await expect(approveBookmarks([101, 102])).resolves.toEqual({
      approved: 2,
    });
    await expect(approveUserBookmarks(7)).resolves.toEqual({ approved: 2 });
    await rejectPendingBookmark({ bookmarkId: 103, reason: '链接失效' });
    await auditReportedBookmark({
      banUser: true,
      bookmarkId: 104,
      decision: 'reject',
      reason: '举报属实',
    });

    expect(requestMock).toHaveBeenNthCalledWith(
      1,
      '/api/exam-file-audit/bookmark/approve',
      { body: JSON.stringify({ bookmarkIds: [101, 102] }), method: 'POST' },
    );
    expect(requestMock).toHaveBeenNthCalledWith(
      2,
      '/api/exam-file-audit/bookmark/approve-user',
      { body: JSON.stringify({ userId: 7 }), method: 'POST' },
    );
    expect(requestMock).toHaveBeenNthCalledWith(
      3,
      '/api/exam-file-audit/bookmark/reject',
      {
        body: JSON.stringify({ bookmarkId: 103, reason: '链接失效' }),
        method: 'POST',
      },
    );
    expect(requestMock).toHaveBeenNthCalledWith(
      4,
      '/api/exam-file-audit/bookmark/audit',
      {
        body: JSON.stringify({
          banUser: true,
          bookmarkId: 104,
          decision: 'reject',
          reason: '举报属实',
        }),
        method: 'POST',
      },
    );
  });

  it('counts one user pending bookmarks through the exact userId filter', async () => {
    requestMock.mockResolvedValueOnce({
      items: [],
      page: 1,
      pageSize: 1,
      total: 3,
    });

    await expect(countPendingBookmarksByUser(7)).resolves.toBe(3);
    expect(requestMock).toHaveBeenCalledWith(
      '/api/exam-file-audit/bookmark/pending?page=1&pageSize=1&userId=7',
    );
  });

  it('only makes http(s) bookmark URLs clickable', () => {
    expect(safeBookmarkURL(' https://example.com/path?q=1 ')).toBe(
      'https://example.com/path?q=1',
    );
    expect(safeBookmarkURL('http://example.com')).toBe('http://example.com');
    expect(safeBookmarkURL('javascript:alert(1)')).toBeUndefined();
    expect(
      safeBookmarkURL('data:text/html,<script>alert(1)</script>'),
    ).toBeUndefined();
    expect(safeBookmarkURL('//example.com')).toBeUndefined();
    expect(safeBookmarkURL('/relative')).toBeUndefined();
    expect(safeBookmarkURL('')).toBeUndefined();
    expect(safeBookmarkURL(undefined)).toBeUndefined();
  });
});
