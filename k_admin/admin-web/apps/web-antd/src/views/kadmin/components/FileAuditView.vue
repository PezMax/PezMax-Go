<!--
  审核工作台（已实装：后端接口见 internal/kadmin/exam_file_audit.go）。

  功能：
  - 试卷资料 / 电子书 / 书签三域切换，每域都有待审核 / 被举报复审双队列、
    统计卡片、独立筛选与分页；
  - 试卷、电子书沿用文件分页预览（pdfjs 按需渲染），预览底部提供快捷审核操作；
    书签是外部链接，详情抽屉展示标题、网址、描述、分类与审核信息；
  - 三域均支持多选一键通过、单个用户的全部待审核条目一键通过；
  - 被举报复审的审核结论必须附带原因并返回给上传用户；书签复审复用同一
    审核操作码与封禁语义，封禁仍只随「举报属实」提交。
-->
<script setup lang="ts">
import type { File as ExamFile } from '#/api/kadmin/generated/file';
import type {
  AuditBookmark,
  ReportedAuditBookmark,
} from '#/api/kadmin/bookmarkAudit';

import {
  CheckOutlined,
  CheckSquareOutlined,
  ClearOutlined,
  CloseOutlined,
  EyeOutlined,
  ReloadOutlined,
  SearchOutlined,
  UsergroupAddOutlined,
} from '@ant-design/icons-vue';
import { useAccess } from '@vben/access';
import { message, Modal } from 'ant-design-vue';
import { computed, onMounted, reactive, ref } from 'vue';

import {
  approveFiles,
  approveUserFiles,
  auditReportedFile,
  countPendingByUser,
  fetchPendingFiles,
  fetchReportedFiles,
  previewKindOf,
  rejectPendingFile,
  resolvePreview,
  type ReportedExamFile,
} from '#/api/kadmin/fileAudit';
import {
  approveBookmarks,
  approveUserBookmarks,
  auditReportedBookmark,
  countPendingBookmarksByUser,
  fetchPendingBookmarks,
  fetchReportedBookmarks,
  rejectPendingBookmark,
  safeBookmarkURL,
} from '#/api/kadmin/bookmarkAudit';

import FilePreviewPager from './FilePreviewPager.vue';

type TablePagination = { current?: number; pageSize?: number };
type AuditDecision = 'approve' | 'reject';
type AuditKind = 'bookmark' | 'ebook' | 'exam';

const { hasAccessByCodes } = useAccess();
const canAudit = computed(() => hasAccessByCodes(['system:file:audit', '*']));

const FILE_TYPE_OPTIONS = [
  { label: '期末', value: 1 },
  { label: '期中', value: 2 },
  { label: '资料', value: 3 },
  { label: '补考', value: 4 },
  { label: '其他学校', value: 5 },
];

function fileTypeText(value?: number) {
  return (
    FILE_TYPE_OPTIONS.find((option) => option.value === value)?.label ?? '-'
  );
}

function fileTypeColor(value?: number) {
  const colors = ['', 'blue', 'cyan', 'geekblue', 'purple', 'orange'];
  return colors[value ?? 0] || 'default';
}

const STATUS_META: Record<number, { color: string; text: string }> = {
  0: { color: 'gold', text: '待审核' },
  1: { color: 'success', text: '已通过' },
  2: { color: 'error', text: '未通过' },
  3: { color: 'volcano', text: '被举报' },
};

function statusMeta(status?: number) {
  return STATUS_META[status ?? 0] ?? STATUS_META[0]!;
}

function formatSize(size?: number) {
  if (!size) return '-';
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(0)} KB`;
  return `${(size / 1024 / 1024).toFixed(1)} MB`;
}

// ---------------------------------------------------------------------------
// 数据加载
// ---------------------------------------------------------------------------

const errorText = ref('');
const activeTab = ref<'pending' | 'reported'>('pending');
// 审核内容域：exam-试卷资料（ptmj_file），ebook-电子书（ptmj_ebook），
// bookmark-书签（ptmj_bookmark）。三域共用同一工作台、权限与审核状态语义。
const activeKind = ref<AuditKind>('exam');

const EBOOK_TYPE_OPTIONS = [
  { label: '教材', value: 1 },
  { label: '教辅/参考书', value: 2 },
  { label: '课外读物', value: 3 },
  { label: '其他', value: 4 },
];

function ebookTypeText(value?: number) {
  return (
    EBOOK_TYPE_OPTIONS.find((option) => option.value === value)?.label ?? '-'
  );
}

const BOOKMARK_RESOURCE_TYPE_OPTIONS = [
  { label: '课程', value: 'course' },
  { label: '博客', value: 'blog' },
  { label: '论文', value: 'paper' },
  { label: '工具', value: 'tool' },
  { label: '娱乐', value: 'entertainment' },
  { label: '其他', value: 'other' },
];

const BOOKMARK_RESOURCE_TYPE_META: Record<
  string,
  { color: string; text: string }
> = {
  blog: { color: 'purple', text: '博客' },
  course: { color: 'blue', text: '课程' },
  entertainment: { color: 'magenta', text: '娱乐' },
  other: { color: 'default', text: '其他' },
  paper: { color: 'cyan', text: '论文' },
  tool: { color: 'geekblue', text: '工具' },
};

function bookmarkResourceTypeMeta(value?: string) {
  return (
    BOOKMARK_RESOURCE_TYPE_META[value ?? ''] ?? {
      color: 'default',
      text: value || '其他',
    }
  );
}

/** 文件/电子书接口只接受这两个 kind；书签走独立的 bookmarkAudit API。 */
function currentFileKind(): 'ebook' | 'exam' {
  return activeKind.value === 'ebook' ? 'ebook' : 'exam';
}

interface QueueState<T = ExamFile> {
  items: T[];
  total: number;
  page: number;
  pageSize: number;
  loading: boolean;
}

const pending = reactive<QueueState>({
  items: [],
  total: 0,
  page: 1,
  pageSize: 10,
  loading: false,
});

const reported = reactive<QueueState>({
  items: [],
  total: 0,
  page: 1,
  pageSize: 10,
  loading: false,
});

// 书签行与文件行字段不同，使用独立队列状态，避免切换域时互相覆盖。
const bookmarkPending = reactive<QueueState<AuditBookmark>>({
  items: [],
  total: 0,
  page: 1,
  pageSize: 10,
  loading: false,
});

const bookmarkReported = reactive<QueueState<ReportedAuditBookmark>>({
  items: [],
  total: 0,
  page: 1,
  pageSize: 10,
  loading: false,
});

const pendingFilters = reactive<{
  fileName: string;
  fileType: number | undefined;
  user: string;
}>({
  fileName: '',
  fileType: undefined,
  user: '',
});

const reportedFilters = reactive<{ keyword: string }>({ keyword: '' });
const bookmarkPendingFilters = reactive<{
  keyword: string;
  resourceType: string | undefined;
  user: string;
}>({
  keyword: '',
  resourceType: undefined,
  user: '',
});

/** 本次会话的审核操作计数（页面内统计展示）。 */
const counters = reactive({ approved: 0, rejected: 0 });

async function loadPending() {
  const kind = activeKind.value;
  if (kind === 'bookmark') {
    bookmarkPending.loading = true;
    errorText.value = '';
    try {
      const result = await fetchPendingBookmarks({
        page: bookmarkPending.page,
        pageSize: bookmarkPending.pageSize,
        keyword: bookmarkPendingFilters.keyword || undefined,
        user: bookmarkPendingFilters.user || undefined,
        resourceType: bookmarkPendingFilters.resourceType,
      });
      bookmarkPending.items = result.items;
      bookmarkPending.total = result.total;
    } catch (error) {
      errorText.value =
        error instanceof Error ? error.message : '加载待审核书签失败';
    } finally {
      bookmarkPending.loading = false;
    }
    return;
  }
  pending.loading = true;
  errorText.value = '';
  try {
    const result = await fetchPendingFiles({
      page: pending.page,
      pageSize: pending.pageSize,
      fileName: pendingFilters.fileName || undefined,
      user: pendingFilters.user || undefined,
      fileType: pendingFilters.fileType,
      kind,
    });
    pending.items = result.items;
    pending.total = result.total;
  } catch (error) {
    errorText.value =
      error instanceof Error ? error.message : '加载待审核文件失败';
  } finally {
    pending.loading = false;
  }
}

async function loadReported() {
  const kind = activeKind.value;
  if (kind === 'bookmark') {
    bookmarkReported.loading = true;
    errorText.value = '';
    try {
      const result = await fetchReportedBookmarks({
        page: bookmarkReported.page,
        pageSize: bookmarkReported.pageSize,
        keyword: reportedFilters.keyword || undefined,
      });
      bookmarkReported.items = result.items;
      bookmarkReported.total = result.total;
    } catch (error) {
      errorText.value =
        error instanceof Error ? error.message : '加载被举报书签失败';
    } finally {
      bookmarkReported.loading = false;
    }
    return;
  }
  reported.loading = true;
  errorText.value = '';
  try {
    const result = await fetchReportedFiles({
      page: reported.page,
      pageSize: reported.pageSize,
      fileName: reportedFilters.keyword || undefined,
      kind,
    });
    reported.items = result.items;
    reported.total = result.total;
  } catch (error) {
    errorText.value =
      error instanceof Error ? error.message : '加载被举报文件失败';
  } finally {
    reported.loading = false;
  }
}

function switchKind(kind: AuditKind) {
  if (activeKind.value === kind) return;
  activeKind.value = kind;
  selectedRowKeys.value = [];
  selectedBookmarkRowKeys.value = [];
  errorText.value = '';
  void refreshAll();
}

async function refreshAll() {
  await Promise.all([loadPending(), loadReported()]);
}

function searchPending() {
  if (activeKind.value === 'bookmark') {
    bookmarkPending.page = 1;
  } else {
    pending.page = 1;
  }
  void loadPending();
}

function resetPendingFilters() {
  if (activeKind.value === 'bookmark') {
    bookmarkPendingFilters.keyword = '';
    bookmarkPendingFilters.user = '';
    bookmarkPendingFilters.resourceType = undefined;
    searchPending();
    return;
  }
  pendingFilters.fileName = '';
  pendingFilters.user = '';
  pendingFilters.fileType = undefined;
  searchPending();
}

function searchReported() {
  if (activeKind.value === 'bookmark') {
    bookmarkReported.page = 1;
  } else {
    reported.page = 1;
  }
  void loadReported();
}

function resetReportedFilters() {
  reportedFilters.keyword = '';
  searchReported();
}

function handlePendingChange(pagination: TablePagination) {
  pending.page = pagination.current ?? 1;
  pending.pageSize = pagination.pageSize ?? 10;
  selectedRowKeys.value = [];
  void loadPending();
}

function handleReportedChange(pagination: TablePagination) {
  reported.page = pagination.current ?? 1;
  reported.pageSize = pagination.pageSize ?? 10;
  void loadReported();
}

function handleBookmarkPendingChange(pagination: TablePagination) {
  bookmarkPending.page = pagination.current ?? 1;
  bookmarkPending.pageSize = pagination.pageSize ?? 10;
  selectedBookmarkRowKeys.value = [];
  void loadPending();
}

function handleBookmarkReportedChange(pagination: TablePagination) {
  bookmarkReported.page = pagination.current ?? 1;
  bookmarkReported.pageSize = pagination.pageSize ?? 10;
  void loadReported();
}

const pendingPagination = computed(() => ({
  current: pending.page,
  pageSize: pending.pageSize,
  pageSizeOptions: ['10', '20', '50'],
  showSizeChanger: true,
  showTotal: (value: number) => `共 ${value} 条`,
  total: pending.total,
}));

const reportedPagination = computed(() => ({
  current: reported.page,
  pageSize: reported.pageSize,
  pageSizeOptions: ['10', '20', '50'],
  showSizeChanger: true,
  showTotal: (value: number) => `共 ${value} 条`,
  total: reported.total,
}));

const bookmarkPendingPagination = computed(() => ({
  current: bookmarkPending.page,
  pageSize: bookmarkPending.pageSize,
  pageSizeOptions: ['10', '20', '50'],
  showSizeChanger: true,
  showTotal: (value: number) => `共 ${value} 条`,
  total: bookmarkPending.total,
}));

const bookmarkReportedPagination = computed(() => ({
  current: bookmarkReported.page,
  pageSize: bookmarkReported.pageSize,
  pageSizeOptions: ['10', '20', '50'],
  showSizeChanger: true,
  showTotal: (value: number) => `共 ${value} 条`,
  total: bookmarkReported.total,
}));

const pendingTotal = computed(() =>
  activeKind.value === 'bookmark' ? bookmarkPending.total : pending.total,
);
const reportedTotal = computed(() =>
  activeKind.value === 'bookmark' ? bookmarkReported.total : reported.total,
);
const queueLoading = computed(() =>
  activeKind.value === 'bookmark'
    ? bookmarkPending.loading || bookmarkReported.loading
    : pending.loading || reported.loading,
);
const auditNoun = computed(() =>
  activeKind.value === 'exam'
    ? '文件'
    : activeKind.value === 'ebook'
      ? '电子书'
      : '书签',
);

// ---------------------------------------------------------------------------
// 多选批量通过 / 按用户一键通过
// ---------------------------------------------------------------------------

const selectedRowKeys = ref<number[]>([]);
const selectedBookmarkRowKeys = ref<number[]>([]);

function onPendingSelect(keys: Array<number | string>) {
  selectedRowKeys.value = keys.map((key) => Number(key));
}

function batchApprove() {
  const count = selectedRowKeys.value.length;
  if (!count) return;
  Modal.confirm({
    title: '批量通过确认',
    content: `将选中的 ${count} 个待审核文件全部通过，通过后用户端立即可见。确认操作？`,
    okText: '确认通过',
    cancelText: '取消',
    onOk: async () => {
      try {
        const { approved } = await approveFiles(
          selectedRowKeys.value,
          currentFileKind(),
        );
        counters.approved += approved;
        message.success(`已通过 ${approved} 个文件`);
        selectedRowKeys.value = [];
        await loadPending();
      } catch (error) {
        message.error(error instanceof Error ? error.message : '批量通过失败');
      }
    },
  });
}

async function approveOne(record: ExamFile) {
  try {
    const { approved } = await approveFiles([record.fileId], currentFileKind());
    counters.approved += approved;
    message.success(`已通过「${record.fileName}」`);
    await loadPending();
  } catch (error) {
    message.error(error instanceof Error ? error.message : '操作失败');
  }
}

function approveUserAll(record: ExamFile) {
  void (async () => {
    try {
      const count = await countPendingByUser(record.userId, currentFileKind());
      if (!count) {
        message.info('该用户当前没有待审核文件');
        return;
      }
      Modal.confirm({
        title: '通过该用户全部待审核文件',
        content: `用户 ${record.createBy}（ID ${record.userId}）当前共有 ${count} 个待审核文件，将全部通过并上架。确认操作？`,
        okText: '全部通过',
        cancelText: '取消',
        onOk: async () => {
          try {
            const { approved } = await approveUserFiles(
              record.userId,
              currentFileKind(),
            );
            counters.approved += approved;
            message.success(
              `已通过用户 ${record.createBy} 的 ${approved} 个文件`,
            );
            selectedRowKeys.value = [];
            await loadPending();
          } catch (error) {
            message.error(error instanceof Error ? error.message : '操作失败');
          }
        },
      });
    } catch (error) {
      message.error(
        error instanceof Error ? error.message : '查询待审核数量失败',
      );
    }
  })();
}

// ---------------------------------------------------------------------------
// 书签域的批量通过 / 按用户一键通过（与试卷、电子书操作口径一致）
// ---------------------------------------------------------------------------

function onBookmarkPendingSelect(keys: Array<number | string>) {
  selectedBookmarkRowKeys.value = keys.map((key) => Number(key));
}

function batchApproveBookmarks() {
  const ids = [...selectedBookmarkRowKeys.value];
  const count = ids.length;
  if (!count) return;
  Modal.confirm({
    title: '批量通过确认',
    content: `将选中的 ${count} 个待审核书签全部通过，通过后用户端立即可见。确认操作？`,
    okText: '确认通过',
    cancelText: '取消',
    onOk: async () => {
      try {
        const { approved } = await approveBookmarks(ids);
        counters.approved += approved;
        message.success(`已通过 ${approved} 个书签`);
        selectedBookmarkRowKeys.value = [];
        await refreshAll();
      } catch (error) {
        message.error(error instanceof Error ? error.message : '批量通过失败');
      }
    },
  });
}

async function approveBookmarkOne(record: AuditBookmark) {
  try {
    const { approved } = await approveBookmarks([record.bookmarkId]);
    counters.approved += approved;
    message.success(`已通过「${record.title}」`);
    selectedBookmarkRowKeys.value = [];
    await refreshAll();
  } catch (error) {
    message.error(error instanceof Error ? error.message : '操作失败');
  }
}

function approveBookmarkUserAll(record: AuditBookmark) {
  void (async () => {
    try {
      const count = await countPendingBookmarksByUser(record.userId);
      if (!count) {
        message.info('该用户当前没有待审核书签');
        return;
      }
      Modal.confirm({
        title: '通过该用户全部待审核书签',
        content: `用户 ${record.userName}（ID ${record.userId}）当前共有 ${count} 个待审核书签，将全部通过并上架。确认操作？`,
        okText: '全部通过',
        cancelText: '取消',
        onOk: async () => {
          try {
            const { approved } = await approveUserBookmarks(record.userId);
            counters.approved += approved;
            message.success(
              `已通过用户 ${record.userName} 的 ${approved} 个书签`,
            );
            selectedBookmarkRowKeys.value = [];
            await refreshAll();
          } catch (error) {
            message.error(error instanceof Error ? error.message : '操作失败');
          }
        },
      });
    } catch (error) {
      message.error(
        error instanceof Error ? error.message : '查询待审核数量失败',
      );
    }
  })();
}

// ---------------------------------------------------------------------------
// 文件预览抽屉
// ---------------------------------------------------------------------------

const preview = reactive({
  open: false,
  loading: false,
  file: null as null | ExamFile,
  url: '',
  pageCount: undefined as number | undefined,
  page: 1,
});

const previewHeight = computed(() =>
  preview.file && previewKindOf(preview.file.fileFormat) === 'unsupported'
    ? 220
    : 540,
);

async function openPreview(record: ExamFile) {
  preview.file = record;
  preview.url = '';
  preview.pageCount = undefined;
  preview.page = 1;
  preview.open = true;
  preview.loading = true;
  try {
    const result = await resolvePreview(record);
    preview.url = result.url;
    preview.pageCount = result.pageCount;
  } catch (error) {
    message.error(error instanceof Error ? error.message : '加载文件预览失败');
    preview.open = false;
  } finally {
    preview.loading = false;
  }
}

/** 预览抽屉快捷操作：直接通过待审核文件。 */
function approveFromPreview() {
  if (!preview.file) return;
  const record = preview.file;
  preview.open = false;
  void approveOne(record);
}

/** 预览抽屉快捷操作：拒绝待审核文件（跳转原因填写）。 */
function rejectFromPreview() {
  if (!preview.file) return;
  const record = preview.file;
  preview.open = false;
  openRejectPending(record);
}

/** 预览抽屉快捷操作：复审被举报文件（跳转复审弹窗填写原因）。 */
function reReviewFromPreview(decision: AuditDecision) {
  if (!preview.file) return;
  const record = preview.file as ReportedExamFile;
  preview.open = false;
  openReReview(record, decision);
}

// ---------------------------------------------------------------------------
// 审核（拒绝 / 被举报复审）
// ---------------------------------------------------------------------------

const audit = reactive({
  open: false,
  mode: 'reported' as 'pending' | 'reported',
  file: null as null | ExamFile,
  decision: 'approve' as AuditDecision,
  banUser: false,
  reason: '',
  submitting: false,
  previewLoading: false,
  previewUrl: '',
  pageCount: undefined as number | undefined,
  page: 1,
});

const auditTitle = computed(() => {
  if (!audit.file) return '文件审核';
  return audit.mode === 'reported'
    ? `被举报文件复审 · ${audit.file.fileName}`
    : `拒绝文件 · ${audit.file.fileName}`;
});

const auditReportInfo = computed(() =>
  audit.mode === 'reported' && audit.file
    ? (audit.file as ReportedExamFile)
    : null,
);

const decisionHint = computed(() =>
  audit.decision === 'approve'
    ? '确认文件无违规内容：举报不属实，文件将恢复上架并对用户可见。'
    : '确认举报属实：文件将下架，并向用户下发整改通知。',
);

const reasonPlaceholder = computed(() => {
  if (audit.mode === 'pending') {
    return '例如：文件清晰度不足，无法识别试卷内容，请重新上传后再提交。';
  }
  return audit.decision === 'approve'
    ? '例如：经复审文件内容无违规，举报不属实，予以恢复上架。'
    : '例如：经复审举报属实，文件包含广告二维码，不予上架。';
});

function openRejectPending(record: ExamFile) {
  audit.mode = 'pending';
  audit.file = record;
  audit.decision = 'reject';
  audit.banUser = false;
  audit.reason = '';
  audit.page = 1;
  audit.previewUrl = '';
  audit.pageCount = undefined;
  audit.open = true;
  void loadAuditPreview(record);
}

function openReReview(
  record: ReportedExamFile,
  decision: AuditDecision = 'approve',
) {
  audit.mode = 'reported';
  audit.file = record;
  audit.decision = decision;
  audit.banUser = false;
  audit.reason = '';
  audit.page = 1;
  audit.previewUrl = '';
  audit.pageCount = undefined;
  audit.open = true;
  void loadAuditPreview(record);
}

async function loadAuditPreview(record: ExamFile) {
  audit.previewLoading = true;
  try {
    const result = await resolvePreview(record);
    audit.previewUrl = result.url;
    audit.pageCount = result.pageCount;
  } catch (error) {
    message.error(error instanceof Error ? error.message : '加载文件预览失败');
  } finally {
    audit.previewLoading = false;
  }
}

async function submitAudit() {
  if (!audit.file) return;
  const reason = audit.reason.trim();
  if (reason.length < 2) {
    message.warning('请填写审核原因（至少 2 个字符），将随结果返回给上传用户');
    return;
  }
  audit.submitting = true;
  try {
    if (audit.mode === 'reported') {
      const decision = audit.decision;
      const banUser = decision === 'reject' && audit.banUser;
      await auditReportedFile({
        fileId: audit.file.fileId,
        decision,
        reason,
        kind: currentFileKind(),
        banUser,
      });
      if (decision === 'approve') {
        counters.approved += 1;
        message.success('复审完成：举报不属实，文件已恢复上架');
      } else {
        counters.rejected += 1;
        message.success(
          banUser
            ? '复审完成：举报属实，文件已下架，上传者已被封禁并收到通知'
            : '复审完成：举报属实，文件已下架，原因已返回给用户',
        );
      }
      await loadReported();
    } else {
      await rejectPendingFile({
        fileId: audit.file.fileId,
        reason,
        kind: currentFileKind(),
      });
      counters.rejected += 1;
      message.success('已拒绝该文件，原因已返回给用户');
      await loadPending();
    }
    audit.open = false;
  } catch (error) {
    message.error(error instanceof Error ? error.message : '提交审核结果失败');
  } finally {
    audit.submitting = false;
  }
}

// ---------------------------------------------------------------------------
// 书签详情抽屉 / 审核弹窗（书签是链接，复用工作台弹窗而非文件预览器）
// ---------------------------------------------------------------------------

const bookmarkDetail = reactive({
  open: false,
  bookmark: null as AuditBookmark | null | ReportedAuditBookmark,
});

const bookmarkDetailReport = computed<null | ReportedAuditBookmark>(() => {
  const bookmark = bookmarkDetail.bookmark;
  return bookmark && 'reportId' in bookmark
    ? (bookmark as ReportedAuditBookmark)
    : null;
});

function openBookmarkDetail(record: AuditBookmark | ReportedAuditBookmark) {
  bookmarkDetail.bookmark = record;
  bookmarkDetail.open = true;
}

const bookmarkAudit = reactive({
  open: false,
  mode: 'pending' as 'pending' | 'reported',
  bookmark: null as AuditBookmark | null,
  decision: 'reject' as AuditDecision,
  banUser: false,
  reason: '',
  submitting: false,
});

const bookmarkAuditReportInfo = computed<null | ReportedAuditBookmark>(() => {
  const bookmark = bookmarkAudit.bookmark;
  return bookmarkAudit.mode === 'reported' && bookmark && 'reportId' in bookmark
    ? (bookmark as ReportedAuditBookmark)
    : null;
});

const bookmarkAuditTitle = computed(() => {
  if (!bookmarkAudit.bookmark) return '书签审核';
  return bookmarkAudit.mode === 'reported'
    ? `被举报书签复审 · ${bookmarkAudit.bookmark.title}`
    : `拒绝书签 · ${bookmarkAudit.bookmark.title}`;
});

const bookmarkDecisionHint = computed(() =>
  bookmarkAudit.decision === 'approve'
    ? '确认书签无违规内容：举报不属实，书签将恢复上架并对用户可见。'
    : '确认举报属实：书签将下架，并向上传用户下发整改通知。',
);

const bookmarkReasonPlaceholder = computed(() => {
  if (bookmarkAudit.mode === 'pending') {
    return '例如：链接已失效或指向与标题不符的内容，请修改后重新提交。';
  }
  return bookmarkAudit.decision === 'approve'
    ? '例如：经复核链接可正常访问且内容合规，举报不属实，予以恢复上架。'
    : '例如：经复核链接指向违规内容，举报属实，予以下架。';
});

function openBookmarkReject(record: AuditBookmark) {
  bookmarkAudit.mode = 'pending';
  bookmarkAudit.bookmark = record;
  bookmarkAudit.decision = 'reject';
  bookmarkAudit.banUser = false;
  bookmarkAudit.reason = '';
  bookmarkAudit.open = true;
}

function openBookmarkReview(
  record: ReportedAuditBookmark,
  decision: AuditDecision = 'approve',
) {
  bookmarkAudit.mode = 'reported';
  bookmarkAudit.bookmark = record;
  bookmarkAudit.decision = decision;
  bookmarkAudit.banUser = false;
  bookmarkAudit.reason = '';
  bookmarkAudit.open = true;
}

function approveBookmarkFromDetail(record: AuditBookmark) {
  bookmarkDetail.open = false;
  void approveBookmarkOne(record);
}

function rejectBookmarkFromDetail(record: AuditBookmark) {
  bookmarkDetail.open = false;
  openBookmarkReject(record);
}

function reviewBookmarkFromDetail(
  record: ReportedAuditBookmark,
  decision: AuditDecision,
) {
  bookmarkDetail.open = false;
  openBookmarkReview(record, decision);
}

async function submitBookmarkAudit() {
  if (!bookmarkAudit.bookmark) return;
  const reason = bookmarkAudit.reason.trim();
  if (reason.length < 2) {
    message.warning('请填写审核原因（至少 2 个字符），将随结果返回给上传用户');
    return;
  }
  const bookmark = bookmarkAudit.bookmark;
  bookmarkAudit.submitting = true;
  try {
    if (bookmarkAudit.mode === 'reported') {
      const decision = bookmarkAudit.decision;
      const banUser = decision === 'reject' && bookmarkAudit.banUser;
      await auditReportedBookmark({
        bookmarkId: bookmark.bookmarkId,
        decision,
        reason,
        banUser,
      });
      if (decision === 'approve') {
        counters.approved += 1;
        message.success('复审完成：举报不属实，书签已恢复上架');
      } else {
        counters.rejected += 1;
        message.success(
          banUser
            ? '复审完成：举报属实，书签已下架，上传者已被封禁并收到通知'
            : '复审完成：举报属实，书签已下架，原因已返回给用户',
        );
      }
    } else {
      await rejectPendingBookmark({
        bookmarkId: bookmark.bookmarkId,
        reason,
      });
      counters.rejected += 1;
      message.success('已拒绝该书签，原因已返回给用户');
    }
    bookmarkAudit.open = false;
    // 处置可能同时改变待审/被举报队列与统计卡片，成功后刷新两个队列。
    await refreshAll();
  } catch (error) {
    message.error(error instanceof Error ? error.message : '提交审核结果失败');
  } finally {
    bookmarkAudit.submitting = false;
  }
}

// ---------------------------------------------------------------------------
// 表格列定义
// ---------------------------------------------------------------------------

const pendingColumns = [
  { title: 'ID', dataIndex: 'fileId', key: 'fileId', width: 70 },
  { title: '文件', key: 'file', width: 250 },
  { title: '上传用户', key: 'user', width: 120 },
  { title: '类型', key: 'fileType', width: 80 },
  { title: '学校 / 科目', key: 'origin', width: 160 },
  { title: '年份', dataIndex: 'fileYear', key: 'fileYear', width: 70 },
  { title: '大小', key: 'fileSize', width: 80 },
  { title: '上传时间', dataIndex: 'createTime', key: 'createTime', width: 150 },
  { title: '操作', key: 'action', width: 310, fixed: 'right' },
];

const reportedColumns = [
  { title: 'ID', dataIndex: 'fileId', key: 'fileId', width: 70 },
  { title: '文件', key: 'file', width: 230 },
  { title: '上传用户', key: 'user', width: 120 },
  {
    title: '举报原因',
    dataIndex: 'reportReason',
    key: 'reportReason',
    width: 230,
    ellipsis: true,
  },
  {
    title: '举报人',
    dataIndex: 'reporterName',
    key: 'reporterName',
    width: 100,
  },
  { title: '举报时间', dataIndex: 'reportTime', key: 'reportTime', width: 150 },
  { title: '操作', key: 'action', width: 120, fixed: 'right' },
];

const bookmarkPendingColumns = [
  { title: 'ID', dataIndex: 'bookmarkId', key: 'bookmarkId', width: 75 },
  { title: '书签', key: 'bookmark', width: 300 },
  { title: '上传用户', key: 'user', width: 120 },
  { title: '资源类型', key: 'resourceType', width: 100 },
  { title: '科目 / 合集', key: 'category', width: 160 },
  { title: '上传时间', dataIndex: 'createTime', key: 'createTime', width: 150 },
  { title: '操作', key: 'action', width: 310, fixed: 'right' },
];

const bookmarkReportedColumns = [
  { title: 'ID', dataIndex: 'bookmarkId', key: 'bookmarkId', width: 75 },
  { title: '书签', key: 'bookmark', width: 280 },
  { title: '上传用户', key: 'user', width: 120 },
  {
    title: '举报原因',
    dataIndex: 'reportReason',
    key: 'reportReason',
    width: 230,
    ellipsis: true,
  },
  {
    title: '举报人',
    dataIndex: 'reporterName',
    key: 'reporterName',
    width: 100,
  },
  { title: '举报时间', dataIndex: 'reportTime', key: 'reportTime', width: 150 },
  { title: '操作', key: 'action', width: 140, fixed: 'right' },
];

onMounted(() => {
  void refreshAll();
});
</script>

<template>
  <div class="page-stack">
    <section class="page-heading">
      <div>
        <h1>文件审核</h1>
        <p>
          待审核与被举报内容的集中审核工作台 · 试卷 ptmj_file / 电子书
          ptmj_ebook / 书签 ptmj_bookmark
        </p>
      </div>
      <a-space wrap>
        <a-radio-group :value="activeKind" @update:value="switchKind">
          <a-radio-button value="exam">试卷资料</a-radio-button>
          <a-radio-button value="ebook">电子书</a-radio-button>
          <a-radio-button value="bookmark">书签</a-radio-button>
        </a-radio-group>
        <a-button :loading="queueLoading" @click="refreshAll">
          <ReloadOutlined />
          刷新
        </a-button>
      </a-space>
    </section>

    <a-row :gutter="16">
      <a-col :md="6" :xs="12">
        <div class="stat-box">
          <span>待审核{{ auditNoun }}</span>
          <strong style="color: #d46b08">{{ pendingTotal }}</strong>
        </div>
      </a-col>
      <a-col :md="6" :xs="12">
        <div class="stat-box">
          <span>被举报待复审{{ auditNoun }}</span>
          <strong style="color: #cf1322">{{ reportedTotal }}</strong>
        </div>
      </a-col>
      <a-col :md="6" :xs="12">
        <div class="stat-box">
          <span>本次已通过</span>
          <strong style="color: #389e0d">{{ counters.approved }}</strong>
        </div>
      </a-col>
      <a-col :md="6" :xs="12">
        <div class="stat-box">
          <span>本次已拒绝</span>
          <strong>{{ counters.rejected }}</strong>
        </div>
      </a-col>
    </a-row>

    <a-alert
      v-if="errorText"
      class="form-alert"
      type="error"
      show-icon
      closable
      :message="errorText"
      @close="errorText = ''"
    />

    <a-tabs v-model:activeKey="activeTab" size="large">
      <a-tab-pane key="pending">
        <template #tab>
          <span
            >待审核<span class="tab-count">{{ pendingTotal }}</span></span
          >
        </template>
        <div v-if="activeKind !== 'bookmark'" class="audit-tab-stack">
          <section class="panel">
            <a-form :model="pendingFilters" layout="inline" class="search-form">
              <a-form-item label="文件名">
                <a-input
                  v-model:value="pendingFilters.fileName"
                  allow-clear
                  class="control-md"
                  placeholder="文件名关键词"
                  @press-enter="searchPending"
                />
              </a-form-item>
              <a-form-item label="上传用户">
                <a-input
                  v-model:value="pendingFilters.user"
                  allow-clear
                  class="control-md"
                  placeholder="用户 ID 或昵称"
                  @press-enter="searchPending"
                />
              </a-form-item>
              <a-form-item label="文件类型">
                <a-select
                  v-model:value="pendingFilters.fileType"
                  allow-clear
                  class="control-md"
                  placeholder="文件类型"
                  :options="FILE_TYPE_OPTIONS"
                />
              </a-form-item>
              <a-form-item>
                <a-space wrap>
                  <a-button type="primary" @click="searchPending">
                    <SearchOutlined />
                    查询
                  </a-button>
                  <a-button @click="resetPendingFilters">
                    <ClearOutlined />
                    重置
                  </a-button>
                </a-space>
              </a-form-item>
            </a-form>
          </section>

          <section class="panel">
            <div class="table-toolbar">
              <a-space wrap>
                <a-button
                  v-if="canAudit"
                  type="primary"
                  :disabled="selectedRowKeys.length === 0"
                  @click="batchApprove"
                >
                  <CheckSquareOutlined />
                  一键通过{{
                    selectedRowKeys.length
                      ? `（已选 ${selectedRowKeys.length} 项）`
                      : ''
                  }}
                </a-button>
                <a-button
                  v-if="selectedRowKeys.length"
                  @click="selectedRowKeys = []"
                >
                  清空选择
                </a-button>
              </a-space>
              <a-tag color="blue">共 {{ pending.total }} 条</a-tag>
            </div>
            <a-table
              row-key="fileId"
              class="compact-user-table"
              size="small"
              :columns="pendingColumns"
              :data-source="pending.items"
              :loading="pending.loading"
              :pagination="pendingPagination"
              :row-selection="{ selectedRowKeys, onChange: onPendingSelect }"
              :scroll="{ x: 1240 }"
              @change="handlePendingChange"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'file'">
                  <div class="name-cell">
                    <strong :title="record.fileName">{{
                      record.fileName
                    }}</strong>
                    <span>
                      {{ record.fileFormat.toUpperCase() }} ·
                      {{ formatSize(record.fileSize) }}
                    </span>
                  </div>
                </template>
                <template v-else-if="column.key === 'user'">
                  <div class="name-cell">
                    <strong>{{ record.createBy }}</strong>
                    <span>ID {{ record.userId }}</span>
                  </div>
                </template>
                <template v-else-if="column.key === 'fileType'">
                  <a-tag v-if="activeKind === 'ebook'" color="green">
                    {{ ebookTypeText(record.fileType) }}
                  </a-tag>
                  <a-tag v-else :color="fileTypeColor(record.fileType)">
                    {{ fileTypeText(record.fileType) }}
                  </a-tag>
                </template>
                <template v-else-if="column.key === 'origin'">
                  <div class="name-cell">
                    <strong>{{
                      activeKind === 'ebook'
                        ? record.fileSubject
                        : record.fileSchool
                    }}</strong>
                    <span>{{ record.fileSubject }}</span>
                  </div>
                </template>
                <template v-else-if="column.key === 'fileSize'">
                  {{ formatSize(record.fileSize) }}
                </template>
                <template v-else-if="column.key === 'action'">
                  <a-space :size="2">
                    <a-button
                      type="link"
                      size="small"
                      @click="openPreview(record)"
                    >
                      <EyeOutlined />
                      预览
                    </a-button>
                    <a-button
                      v-if="canAudit"
                      type="link"
                      size="small"
                      @click="approveOne(record)"
                    >
                      <CheckOutlined />
                      通过
                    </a-button>
                    <a-button
                      v-if="canAudit"
                      type="link"
                      size="small"
                      danger
                      @click="openRejectPending(record)"
                    >
                      <CloseOutlined />
                      拒绝
                    </a-button>
                    <a-tooltip
                      v-if="canAudit"
                      title="通过该用户当前全部待审核文件"
                    >
                      <a-button
                        type="link"
                        size="small"
                        @click="approveUserAll(record)"
                      >
                        <UsergroupAddOutlined />
                        通过TA全部
                      </a-button>
                    </a-tooltip>
                  </a-space>
                </template>
              </template>
            </a-table>
          </section>
        </div>

        <!-- 书签待审：独立字段与类型，但统计、筛选、多选批量通过与文件域一致 -->
        <div v-else class="audit-tab-stack">
          <section class="panel">
            <a-form
              :model="bookmarkPendingFilters"
              layout="inline"
              class="search-form"
            >
              <a-form-item label="书签">
                <a-input
                  v-model:value="bookmarkPendingFilters.keyword"
                  allow-clear
                  class="control-md"
                  placeholder="标题、网址或描述"
                  @press-enter="searchPending"
                />
              </a-form-item>
              <a-form-item label="上传用户">
                <a-input
                  v-model:value="bookmarkPendingFilters.user"
                  allow-clear
                  class="control-md"
                  placeholder="用户 ID 或昵称"
                  @press-enter="searchPending"
                />
              </a-form-item>
              <a-form-item label="资源类型">
                <a-select
                  v-model:value="bookmarkPendingFilters.resourceType"
                  allow-clear
                  class="control-md"
                  placeholder="资源类型"
                  :options="BOOKMARK_RESOURCE_TYPE_OPTIONS"
                />
              </a-form-item>
              <a-form-item>
                <a-space wrap>
                  <a-button type="primary" @click="searchPending">
                    <SearchOutlined />
                    查询
                  </a-button>
                  <a-button @click="resetPendingFilters">
                    <ClearOutlined />
                    重置
                  </a-button>
                </a-space>
              </a-form-item>
            </a-form>
          </section>

          <section class="panel">
            <div class="table-toolbar">
              <a-space wrap>
                <a-button
                  v-if="canAudit"
                  type="primary"
                  :disabled="selectedBookmarkRowKeys.length === 0"
                  @click="batchApproveBookmarks"
                >
                  <CheckSquareOutlined />
                  一键通过{{
                    selectedBookmarkRowKeys.length
                      ? `（已选 ${selectedBookmarkRowKeys.length} 项）`
                      : ''
                  }}
                </a-button>
                <a-button
                  v-if="selectedBookmarkRowKeys.length"
                  @click="selectedBookmarkRowKeys = []"
                >
                  清空选择
                </a-button>
              </a-space>
              <a-tag color="blue">共 {{ bookmarkPending.total }} 条</a-tag>
            </div>
            <a-table
              row-key="bookmarkId"
              class="compact-user-table"
              size="small"
              :columns="bookmarkPendingColumns"
              :data-source="bookmarkPending.items"
              :loading="bookmarkPending.loading"
              :pagination="bookmarkPendingPagination"
              :row-selection="{
                selectedRowKeys: selectedBookmarkRowKeys,
                onChange: onBookmarkPendingSelect,
              }"
              :scroll="{ x: 1220 }"
              @change="handleBookmarkPendingChange"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'bookmark'">
                  <div class="name-cell">
                    <strong :title="record.title">{{ record.title }}</strong>
                    <a
                      v-if="safeBookmarkURL(record.url)"
                      class="bookmark-url"
                      :href="safeBookmarkURL(record.url)"
                      :title="record.url"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      {{ record.url }}
                    </a>
                    <span v-else class="bookmark-url" :title="record.url">
                      {{ record.url || '未填写网址' }}
                    </span>
                  </div>
                </template>
                <template v-else-if="column.key === 'user'">
                  <div class="name-cell">
                    <strong>{{ record.userName || record.createBy }}</strong>
                    <span>ID {{ record.userId }}</span>
                  </div>
                </template>
                <template v-else-if="column.key === 'resourceType'">
                  <a-tag
                    :color="bookmarkResourceTypeMeta(record.resourceType).color"
                  >
                    {{ bookmarkResourceTypeMeta(record.resourceType).text }}
                  </a-tag>
                </template>
                <template v-else-if="column.key === 'category'">
                  <div class="name-cell">
                    <strong>{{ record.subject || '-' }}</strong>
                    <span>{{ record.collection || '未归入合集' }}</span>
                  </div>
                </template>
                <template v-else-if="column.key === 'action'">
                  <a-space :size="2">
                    <a-button
                      type="link"
                      size="small"
                      @click="openBookmarkDetail(record)"
                    >
                      <EyeOutlined />
                      详情
                    </a-button>
                    <a-button
                      v-if="canAudit"
                      type="link"
                      size="small"
                      @click="approveBookmarkOne(record)"
                    >
                      <CheckOutlined />
                      通过
                    </a-button>
                    <a-button
                      v-if="canAudit"
                      type="link"
                      size="small"
                      danger
                      @click="openBookmarkReject(record)"
                    >
                      <CloseOutlined />
                      拒绝
                    </a-button>
                    <a-tooltip
                      v-if="canAudit"
                      title="通过该用户当前全部待审核书签"
                    >
                      <a-button
                        type="link"
                        size="small"
                        @click="approveBookmarkUserAll(record)"
                      >
                        <UsergroupAddOutlined />
                        通过TA全部
                      </a-button>
                    </a-tooltip>
                  </a-space>
                </template>
              </template>
            </a-table>
          </section>
        </div>
      </a-tab-pane>

      <a-tab-pane key="reported">
        <template #tab>
          <span>
            被举报复审<span class="tab-count tab-count-danger">{{
              reportedTotal
            }}</span>
          </span>
        </template>
        <div v-if="activeKind !== 'bookmark'" class="audit-tab-stack">
          <section class="panel">
            <a-form
              :model="reportedFilters"
              layout="inline"
              class="search-form"
            >
              <a-form-item label="关键词">
                <a-input
                  v-model:value="reportedFilters.keyword"
                  allow-clear
                  class="control-lg"
                  placeholder="文件名或举报原因"
                  @press-enter="searchReported"
                />
              </a-form-item>
              <a-form-item>
                <a-space wrap>
                  <a-button type="primary" @click="searchReported">
                    <SearchOutlined />
                    查询
                  </a-button>
                  <a-button @click="resetReportedFilters">
                    <ClearOutlined />
                    重置
                  </a-button>
                </a-space>
              </a-form-item>
            </a-form>
          </section>

          <section class="panel">
            <div class="table-toolbar">
              <span class="muted-text">
                复审需给出审核结论与原因，结果将返回给上传用户
              </span>
              <a-tag color="volcano">共 {{ reported.total }} 条</a-tag>
            </div>
            <a-table
              row-key="fileId"
              class="compact-user-table"
              size="small"
              :columns="reportedColumns"
              :data-source="reported.items"
              :loading="reported.loading"
              :pagination="reportedPagination"
              :scroll="{ x: 1020 }"
              @change="handleReportedChange"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'file'">
                  <div class="name-cell">
                    <strong :title="record.fileName">{{
                      record.fileName
                    }}</strong>
                    <span>
                      {{ record.fileFormat.toUpperCase() }} ·
                      {{ formatSize(record.fileSize) }}
                    </span>
                  </div>
                </template>
                <template v-else-if="column.key === 'user'">
                  <div class="name-cell">
                    <strong>{{ record.createBy }}</strong>
                    <span>ID {{ record.userId }}</span>
                  </div>
                </template>
                <template v-else-if="column.key === 'reportReason'">
                  <a-tooltip :title="record.reportReason">
                    <span class="report-reason">{{ record.reportReason }}</span>
                  </a-tooltip>
                </template>
                <template v-else-if="column.key === 'action'">
                  <a-space :size="2">
                    <a-button
                      type="link"
                      size="small"
                      @click="openPreview(record)"
                    >
                      <EyeOutlined />
                      预览
                    </a-button>
                    <a-button
                      v-if="canAudit"
                      type="primary"
                      size="small"
                      danger
                      @click="openReReview(record)"
                    >
                      复审
                    </a-button>
                  </a-space>
                </template>
              </template>
            </a-table>
          </section>
        </div>

        <!-- 书签被举报：复用 /bookmark/audit 同一复审路径，可分别选择不属实/属实 -->
        <div v-else class="audit-tab-stack">
          <section class="panel">
            <a-form
              :model="reportedFilters"
              layout="inline"
              class="search-form"
            >
              <a-form-item label="关键词">
                <a-input
                  v-model:value="reportedFilters.keyword"
                  allow-clear
                  class="control-lg"
                  placeholder="标题、网址或举报原因"
                  @press-enter="searchReported"
                />
              </a-form-item>
              <a-form-item>
                <a-space wrap>
                  <a-button type="primary" @click="searchReported">
                    <SearchOutlined />
                    查询
                  </a-button>
                  <a-button @click="resetReportedFilters">
                    <ClearOutlined />
                    重置
                  </a-button>
                </a-space>
              </a-form-item>
            </a-form>
          </section>

          <section class="panel">
            <div class="table-toolbar">
              <span class="muted-text">
                复审需给出审核结论与原因，结果将返回给上传用户
              </span>
              <a-tag color="volcano">共 {{ bookmarkReported.total }} 条</a-tag>
            </div>
            <a-table
              row-key="bookmarkId"
              class="compact-user-table"
              size="small"
              :columns="bookmarkReportedColumns"
              :data-source="bookmarkReported.items"
              :loading="bookmarkReported.loading"
              :pagination="bookmarkReportedPagination"
              :scroll="{ x: 1100 }"
              @change="handleBookmarkReportedChange"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'bookmark'">
                  <div class="name-cell">
                    <strong :title="record.title">{{ record.title }}</strong>
                    <a
                      v-if="safeBookmarkURL(record.url)"
                      class="bookmark-url"
                      :href="safeBookmarkURL(record.url)"
                      :title="record.url"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      {{ record.url }}
                    </a>
                    <span v-else class="bookmark-url" :title="record.url">
                      {{ record.url || '未填写网址' }}
                    </span>
                  </div>
                </template>
                <template v-else-if="column.key === 'user'">
                  <div class="name-cell">
                    <strong>{{ record.userName || record.createBy }}</strong>
                    <span>ID {{ record.userId }}</span>
                  </div>
                </template>
                <template v-else-if="column.key === 'reportReason'">
                  <a-tooltip :title="record.reportReason">
                    <span class="report-reason">{{ record.reportReason }}</span>
                  </a-tooltip>
                </template>
                <template v-else-if="column.key === 'action'">
                  <a-space :size="2">
                    <a-button
                      type="link"
                      size="small"
                      @click="openBookmarkDetail(record)"
                    >
                      <EyeOutlined />
                      详情
                    </a-button>
                    <a-button
                      v-if="canAudit"
                      type="primary"
                      size="small"
                      danger
                      @click="openBookmarkReview(record)"
                    >
                      复审
                    </a-button>
                  </a-space>
                </template>
              </template>
            </a-table>
          </section>
        </div>
      </a-tab-pane>
    </a-tabs>

    <a-drawer
      v-model:open="preview.open"
      title="文件预览"
      width="820"
      :destroy-on-close="true"
    >
      <a-spin v-if="preview.file" :spinning="preview.loading">
        <a-descriptions size="small" bordered :column="2" class="audit-desc">
          <a-descriptions-item label="文件名" :span="2">
            {{ preview.file.fileName }}
          </a-descriptions-item>
          <a-descriptions-item label="上传用户">
            {{ preview.file.createBy }}（ID {{ preview.file.userId }}）
          </a-descriptions-item>
          <a-descriptions-item label="状态">
            <a-tag :color="statusMeta(preview.file.fileStatus).color">
              {{ statusMeta(preview.file.fileStatus).text }}
            </a-tag>
          </a-descriptions-item>
          <a-descriptions-item label="学校 / 科目">
            {{ preview.file.fileSchool }} · {{ preview.file.fileSubject }}
          </a-descriptions-item>
          <a-descriptions-item label="类型 / 年份">
            {{ fileTypeText(preview.file.fileType) }} ·
            {{ preview.file.fileYear }}
          </a-descriptions-item>
          <a-descriptions-item label="格式 / 大小">
            {{ preview.file.fileFormat.toUpperCase() }} ·
            {{ formatSize(preview.file.fileSize) }}
          </a-descriptions-item>
          <a-descriptions-item label="上传时间">
            {{ preview.file.createTime }}
          </a-descriptions-item>
        </a-descriptions>
        <FilePreviewPager
          v-model:page="preview.page"
          :file-name="preview.file.fileName"
          :file-format="preview.file.fileFormat"
          :file-url="preview.url"
          :page-count="preview.pageCount"
          :height="previewHeight"
        />
        <a-space
          v-if="canAudit && preview.file.fileStatus === 0"
          wrap
          class="preview-actions"
        >
          <a-button type="primary" @click="approveFromPreview">
            <CheckOutlined />
            通过
          </a-button>
          <a-button danger @click="rejectFromPreview">
            <CloseOutlined />
            拒绝
          </a-button>
          <span class="muted-text"
            >通过后文件立即上架；拒绝需填写原因并返回给用户</span
          >
        </a-space>
        <a-space
          v-else-if="canAudit && preview.file.fileStatus === 3"
          wrap
          class="preview-actions"
        >
          <a-button type="primary" @click="reReviewFromPreview('approve')">
            <CheckOutlined />
            复审通过（举报不属实）
          </a-button>
          <a-button danger @click="reReviewFromPreview('reject')">
            <CloseOutlined />
            复审拒绝（举报属实）
          </a-button>
          <span class="muted-text"
            >下一步需填写审核原因，结论与原因将返回给上传用户</span
          >
        </a-space>
      </a-spin>
    </a-drawer>

    <a-modal
      :open="audit.open"
      :title="auditTitle"
      width="1020px"
      :confirm-loading="audit.submitting"
      :mask-closable="false"
      :destroy-on-close="true"
      :ok-text="audit.mode === 'reported' ? '提交复审结果' : '确认拒绝'"
      :ok-button-props="{ danger: audit.decision === 'reject' }"
      cancel-text="取消"
      @ok="submitAudit"
      @cancel="audit.open = false"
    >
      <a-alert
        v-if="auditReportInfo"
        class="form-alert"
        type="warning"
        show-icon
      >
        <template #message>
          举报原因：{{ auditReportInfo.reportReason }}
        </template>
        <template #description>
          举报人：{{ auditReportInfo.reporterName }} · 举报时间：{{
            auditReportInfo.reportTime
          }}
        </template>
      </a-alert>

      <a-descriptions
        v-if="audit.file"
        size="small"
        bordered
        :column="3"
        class="audit-desc"
      >
        <a-descriptions-item label="文件 ID">
          {{ audit.file.fileId }}
        </a-descriptions-item>
        <a-descriptions-item label="上传用户">
          {{ audit.file.createBy }}（ID {{ audit.file.userId }}）
        </a-descriptions-item>
        <a-descriptions-item label="类型 / 年份">
          {{ fileTypeText(audit.file.fileType) }} · {{ audit.file.fileYear }}
        </a-descriptions-item>
        <a-descriptions-item label="学校 / 科目" :span="2">
          {{ audit.file.fileSchool }} · {{ audit.file.fileSubject }}
        </a-descriptions-item>
        <a-descriptions-item label="格式 / 大小">
          {{ audit.file.fileFormat.toUpperCase() }} ·
          {{ formatSize(audit.file.fileSize) }}
        </a-descriptions-item>
      </a-descriptions>

      <a-row :gutter="16" class="audit-modal-body">
        <a-col :lg="14" :xs="24">
          <a-spin :spinning="audit.previewLoading">
            <FilePreviewPager
              v-if="audit.file"
              v-model:page="audit.page"
              :file-name="audit.file.fileName"
              :file-format="audit.file.fileFormat"
              :file-url="audit.previewUrl"
              :page-count="audit.pageCount"
              :height="400"
            />
          </a-spin>
        </a-col>
        <a-col :lg="10" :xs="24">
          <a-form layout="vertical">
            <a-form-item
              v-if="audit.mode === 'reported'"
              label="审核结论"
              required
            >
              <a-radio-group
                v-model:value="audit.decision"
                button-style="solid"
                class="audit-decision"
              >
                <a-radio-button value="approve"
                  >通过（举报不属实）</a-radio-button
                >
                <a-radio-button value="reject">拒绝（举报属实）</a-radio-button>
              </a-radio-group>
              <p class="muted-text">{{ decisionHint }}</p>
            </a-form-item>
            <a-form-item label="审核原因" required>
              <a-textarea
                v-model:value="audit.reason"
                :rows="6"
                :maxlength="200"
                show-count
                :placeholder="reasonPlaceholder"
              />
              <p class="muted-text">审核结果与原因将返回给上传用户。</p>
            </a-form-item>
            <a-form-item
              v-if="audit.mode === 'reported' && audit.decision === 'reject'"
              label="附加处置"
            >
              <a-switch v-model:checked="audit.banUser" />
              <span class="ban-label">同时封禁上传者</span>
              <p class="muted-text ban-warning">
                封禁后该账号立即停用，存量登录会话下一次请求即返回
                401；需在「平台用户」中手动解封。请确认举报属实后再勾选。
              </p>
            </a-form-item>
          </a-form>
        </a-col>
      </a-row>
    </a-modal>

    <a-drawer
      v-model:open="bookmarkDetail.open"
      title="书签详情"
      width="700"
      :destroy-on-close="true"
    >
      <template v-if="bookmarkDetail.bookmark">
        <a-descriptions size="small" bordered :column="2" class="audit-desc">
          <a-descriptions-item label="书签 ID">
            {{ bookmarkDetail.bookmark.bookmarkId }}
          </a-descriptions-item>
          <a-descriptions-item label="当前状态">
            <a-tag :color="statusMeta(bookmarkDetail.bookmark.status).color">
              {{ statusMeta(bookmarkDetail.bookmark.status).text }}
            </a-tag>
          </a-descriptions-item>
          <a-descriptions-item label="标题" :span="2">
            {{ bookmarkDetail.bookmark.title }}
          </a-descriptions-item>
          <a-descriptions-item label="网址" :span="2">
            <a
              v-if="safeBookmarkURL(bookmarkDetail.bookmark.url)"
              :href="safeBookmarkURL(bookmarkDetail.bookmark.url)"
              class="bookmark-detail-url"
              target="_blank"
              rel="noopener noreferrer"
            >
              {{ bookmarkDetail.bookmark.url }}
            </a>
            <span v-else class="bookmark-detail-url">{{
              bookmarkDetail.bookmark.url
            }}</span>
          </a-descriptions-item>
          <a-descriptions-item label="描述" :span="2">
            {{ bookmarkDetail.bookmark.description || '-' }}
          </a-descriptions-item>
          <a-descriptions-item label="上传用户">
            {{
              bookmarkDetail.bookmark.userName ||
              bookmarkDetail.bookmark.createBy
            }}（ID {{ bookmarkDetail.bookmark.userId }}）
          </a-descriptions-item>
          <a-descriptions-item label="资源类型">
            <a-tag
              :color="
                bookmarkResourceTypeMeta(bookmarkDetail.bookmark.resourceType)
                  .color
              "
            >
              {{
                bookmarkResourceTypeMeta(bookmarkDetail.bookmark.resourceType)
                  .text
              }}
            </a-tag>
          </a-descriptions-item>
          <a-descriptions-item label="科目">
            {{ bookmarkDetail.bookmark.subject || '-' }}
          </a-descriptions-item>
          <a-descriptions-item label="合集">
            {{ bookmarkDetail.bookmark.collection || '-' }}
          </a-descriptions-item>
          <a-descriptions-item label="上传时间">
            {{ bookmarkDetail.bookmark.createTime || '-' }}
          </a-descriptions-item>
          <a-descriptions-item label="最近更新">
            {{ bookmarkDetail.bookmark.updateTime || '-' }}
          </a-descriptions-item>
          <a-descriptions-item label="最近处置人">
            {{ bookmarkDetail.bookmark.updateBy || '-' }}
          </a-descriptions-item>
          <a-descriptions-item label="审核备注">
            {{ bookmarkDetail.bookmark.remark || '-' }}
          </a-descriptions-item>
        </a-descriptions>

        <a-alert
          v-if="bookmarkDetailReport"
          class="form-alert"
          type="warning"
          show-icon
        >
          <template #message>
            举报原因：{{ bookmarkDetailReport.reportReason }}
          </template>
          <template #description>
            举报人：{{ bookmarkDetailReport.reporterName }} · 举报时间：{{
              bookmarkDetailReport.reportTime
            }}
          </template>
        </a-alert>

        <a-space
          v-if="canAudit && bookmarkDetail.bookmark.status === 0"
          wrap
          class="preview-actions"
        >
          <a-button
            type="primary"
            @click="approveBookmarkFromDetail(bookmarkDetail.bookmark)"
          >
            <CheckOutlined />
            通过
          </a-button>
          <a-button
            danger
            @click="rejectBookmarkFromDetail(bookmarkDetail.bookmark)"
          >
            <CloseOutlined />
            拒绝
          </a-button>
          <span class="muted-text"
            >通过后书签立即上架；拒绝需填写原因并返回给用户</span
          >
        </a-space>
        <a-space
          v-else-if="
            canAudit &&
            bookmarkDetail.bookmark.status === 3 &&
            bookmarkDetailReport
          "
          wrap
          class="preview-actions"
        >
          <a-button
            type="primary"
            @click="reviewBookmarkFromDetail(bookmarkDetailReport, 'approve')"
          >
            <CheckOutlined />
            复审通过（举报不属实）
          </a-button>
          <a-button
            danger
            @click="reviewBookmarkFromDetail(bookmarkDetailReport, 'reject')"
          >
            <CloseOutlined />
            复审拒绝（举报属实）
          </a-button>
          <span class="muted-text"
            >下一步需填写审核原因，结论与原因将返回给上传用户</span
          >
        </a-space>
        <p v-else-if="!canAudit" class="muted-text">
          当前账号仅有查看权限，不能通过、拒绝或复审书签。
        </p>
      </template>
    </a-drawer>

    <a-modal
      :open="bookmarkAudit.open"
      :title="bookmarkAuditTitle"
      width="760px"
      :confirm-loading="bookmarkAudit.submitting"
      :mask-closable="false"
      :destroy-on-close="true"
      :ok-text="bookmarkAudit.mode === 'reported' ? '提交复审结果' : '确认拒绝'"
      :ok-button-props="{ danger: bookmarkAudit.decision === 'reject' }"
      cancel-text="取消"
      @ok="submitBookmarkAudit"
      @cancel="bookmarkAudit.open = false"
    >
      <a-alert
        v-if="bookmarkAuditReportInfo"
        class="form-alert"
        type="warning"
        show-icon
      >
        <template #message>
          举报原因：{{ bookmarkAuditReportInfo.reportReason }}
        </template>
        <template #description>
          举报人：{{ bookmarkAuditReportInfo.reporterName }} · 举报时间：{{
            bookmarkAuditReportInfo.reportTime
          }}
        </template>
      </a-alert>

      <a-descriptions
        v-if="bookmarkAudit.bookmark"
        size="small"
        bordered
        :column="2"
        class="audit-desc"
      >
        <a-descriptions-item label="书签 ID">
          {{ bookmarkAudit.bookmark.bookmarkId }}
        </a-descriptions-item>
        <a-descriptions-item label="上传用户">
          {{
            bookmarkAudit.bookmark.userName || bookmarkAudit.bookmark.createBy
          }}（ID {{ bookmarkAudit.bookmark.userId }}）
        </a-descriptions-item>
        <a-descriptions-item label="标题" :span="2">
          {{ bookmarkAudit.bookmark.title }}
        </a-descriptions-item>
        <a-descriptions-item label="网址" :span="2">
          <a
            v-if="safeBookmarkURL(bookmarkAudit.bookmark.url)"
            :href="safeBookmarkURL(bookmarkAudit.bookmark.url)"
            class="bookmark-detail-url"
            target="_blank"
            rel="noopener noreferrer"
          >
            {{ bookmarkAudit.bookmark.url }}
          </a>
          <span v-else class="bookmark-detail-url">{{
            bookmarkAudit.bookmark.url
          }}</span>
        </a-descriptions-item>
        <a-descriptions-item label="资源类型">
          <a-tag
            :color="
              bookmarkResourceTypeMeta(bookmarkAudit.bookmark.resourceType)
                .color
            "
          >
            {{
              bookmarkResourceTypeMeta(bookmarkAudit.bookmark.resourceType).text
            }}
          </a-tag>
        </a-descriptions-item>
        <a-descriptions-item label="科目 / 合集">
          {{ bookmarkAudit.bookmark.subject || '-' }} ·
          {{ bookmarkAudit.bookmark.collection || '-' }}
        </a-descriptions-item>
      </a-descriptions>

      <a-form layout="vertical">
        <a-form-item
          v-if="bookmarkAudit.mode === 'reported'"
          label="审核结论"
          required
        >
          <a-radio-group
            v-model:value="bookmarkAudit.decision"
            button-style="solid"
            class="audit-decision"
          >
            <a-radio-button value="approve">通过（举报不属实）</a-radio-button>
            <a-radio-button value="reject">拒绝（举报属实）</a-radio-button>
          </a-radio-group>
          <p class="muted-text">{{ bookmarkDecisionHint }}</p>
        </a-form-item>
        <a-form-item label="审核原因" required>
          <a-textarea
            v-model:value="bookmarkAudit.reason"
            :rows="6"
            :maxlength="200"
            show-count
            :placeholder="bookmarkReasonPlaceholder"
          />
          <p class="muted-text">审核结果与原因将返回给上传用户。</p>
        </a-form-item>
        <a-form-item
          v-if="
            bookmarkAudit.mode === 'reported' &&
            bookmarkAudit.decision === 'reject'
          "
          label="附加处置"
        >
          <a-switch v-model:checked="bookmarkAudit.banUser" />
          <span class="ban-label">同时封禁上传者</span>
          <p class="muted-text ban-warning">
            封禁后该账号立即停用，存量登录会话下一次请求即返回
            401；需在「平台用户」中手动解封。请确认举报属实后再勾选。
          </p>
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.audit-tab-stack {
  display: grid;
  gap: 16px;
}

.tab-count {
  display: inline-block;
  min-width: 18px;
  margin-left: 6px;
  padding: 0 5px;
  border-radius: 9px;
  background: hsl(var(--primary) / 15%);
  color: hsl(var(--primary));
  font-size: 12px;
  line-height: 18px;
  text-align: center;
}

.tab-count-danger {
  background: #cf132226;
  color: #f5222d;
}

.report-reason {
  color: #cf1322;
}

.name-cell a.bookmark-url {
  max-width: 260px;
  overflow: hidden;
  color: hsl(var(--primary));
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.name-cell a.bookmark-url:hover {
  text-decoration: underline;
}

.bookmark-detail-url {
  word-break: break-all;
}

.audit-desc {
  margin-bottom: 16px;
}

.preview-actions {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--kadmin-border, hsl(var(--border)));
}

.audit-modal-body {
  margin-top: 4px;
}

.audit-decision {
  display: flex;
  flex-wrap: wrap;
}

.ban-label {
  margin-left: 8px;
}

.ban-warning {
  margin: 6px 0 0;
  color: #cf1322;
}
</style>
