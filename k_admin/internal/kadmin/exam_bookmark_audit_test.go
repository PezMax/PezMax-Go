package kadmin

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func newExamBookmarkAuditEngine(t *testing.T, store *Store, adminID int64) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/exam-file-audit/bookmark", func(c *gin.Context) {
		c.Set("vben_user_id", adminID)
		c.Next()
	})
	group.GET("/pending", store.examBookmarkAuditPending)
	group.GET("/reported", store.examBookmarkAuditReported)
	group.POST("/approve", store.examBookmarkAuditApprove)
	group.POST("/approve-user", store.examBookmarkAuditApproveUser)
	group.POST("/reject", store.examBookmarkAuditReject)
	group.POST("/audit", store.examBookmarkAuditReview)
	return engine
}

// seedExamBookmarkAuditRow 在通用书签种子之上补齐审核队列展示字段。
func seedExamBookmarkAuditRow(db *fakeDatumDB, id, userID int64, title, url, resourceType, createBy string, status int64) {
	seedBookmarkRow(db, id, userID, title, url, resourceType, "默认合集", status)
	row := db.bookmarks[id]
	row["description"] = "书签描述：" + title
	row["subject"] = "数学"
	row["cover_image"] = "https://cdn.example.com/covers/" + toDatumString(id) + ".png"
	row["create_by"] = createBy
	row["update_by"] = createBy
	row["create_time"] = "2026-11-01 09:00:00"
	row["update_time"] = "2026-11-01 09:00:00"
}

func seedExamBookmarkAuditReport(db *fakeDatumDB, bookmarkID, reporterID int64, reason, result, createTime string) int64 {
	db.nextDownloadID++
	id := db.nextDownloadID
	db.bookmarkReports = append(db.bookmarkReports, map[string]interface{}{
		"report_id": id, "bookmark_id": bookmarkID, "user_id": reporterID,
		"reason": reason, "result": result, "remark": "",
		"create_by": toDatumString(reporterID), "update_by": toDatumString(reporterID),
		"create_time": createTime, "update_time": createTime,
	})
	return id
}

func examBookmarkAuditItemByID(t *testing.T, data map[string]interface{}, bookmarkID int64) map[string]interface{} {
	t.Helper()
	for _, raw := range examAuditItems(t, data) {
		item := raw.(map[string]interface{})
		if toDatumInt64(item["bookmarkId"]) == bookmarkID {
			return item
		}
	}
	t.Fatalf("bookmark %d missing from items: %v", bookmarkID, data["items"])
	return nil
}

func examBookmarkAuditReportByID(t *testing.T, db *fakeDatumDB, reportID int64) map[string]interface{} {
	t.Helper()
	for _, report := range db.bookmarkReports {
		if toDatumInt64(report["report_id"]) == reportID {
			return report
		}
	}
	t.Fatalf("bookmark report %d not found", reportID)
	return nil
}

func TestExamBookmarkAuditPendingQueue(t *testing.T) {
	store, db := newDatumAuthStore(t, nil)
	seedDatumUser(t, db, "alice", "secret5", "1", false)
	seedDatumUser(t, db, "bob", "secret5", "1", false)
	aliceID, bobID := db.seedUserID("alice"), db.seedUserID("bob")
	seedExamBookmarkAuditRow(db, 8101, aliceID, "高数书签", "https://math.example.com/a", "course", "alice", 0)
	seedExamBookmarkAuditRow(db, 8102, aliceID, "物理书签", "https://physics.example.com/b", "tool", "alice", 0)
	seedExamBookmarkAuditRow(db, 8103, aliceID, "已通过书签", "https://approved.example.com", "course", "alice", 1)
	seedExamBookmarkAuditRow(db, 8104, aliceID, "已删除书签", "https://deleted.example.com", "course", "alice", 0)
	seedExamBookmarkAuditRow(db, 8105, aliceID, "被举报书签", "https://reported.example.com", "course", "alice", 3)
	seedExamBookmarkAuditRow(db, 8106, bobID, "英语书签", "https://english.example.com", "course", "bob", 0)
	db.bookmarks[8104]["del_flag"] = int64(1)
	db.bookmarks[8101]["create_time"] = "2026-11-01 09:00:00"
	db.bookmarks[8102]["create_time"] = "2026-11-02 09:00:00"
	db.bookmarks[8106]["create_time"] = "2026-11-03 09:00:00"
	engine := newExamBookmarkAuditEngine(t, store, 1)

	data := examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/pending?page=1&pageSize=10", "", nil))
	if total := toDatumInt64(data["total"]); total != 3 {
		t.Fatalf("bookmark pending total = %d, want 3 (approved/reported/deleted excluded)", total)
	}
	if page, size := toDatumInt64(data["page"]), toDatumInt64(data["pageSize"]); page != 1 || size != 10 {
		t.Fatalf("bookmark pending pagination = page %d size %d, want 1/10", page, size)
	}
	items := examAuditItems(t, data)
	if len(items) != 3 || toDatumInt64(items[0].(map[string]interface{})["bookmarkId"]) != 8106 {
		t.Fatalf("bookmark pending order = %v, want newest create_time/id first", items)
	}
	item := examBookmarkAuditItemByID(t, data, 8101)
	if toDatumString(item["kind"]) != "bookmark" || toDatumString(item["title"]) != "高数书签" ||
		toDatumString(item["url"]) != "https://math.example.com/a" ||
		toDatumString(item["resourceType"]) != "course" || toDatumString(item["subject"]) != "数学" ||
		toDatumString(item["collection"]) != "默认合集" || toDatumString(item["description"]) != "书签描述：高数书签" ||
		toDatumString(item["coverImage"]) != "https://cdn.example.com/covers/8101.png" {
		t.Fatalf("bookmark pending item lost bookmark fields: %v", item)
	}
	if toDatumInt64(item["status"]) != 0 || toDatumInt64(item["userId"]) != aliceID ||
		toDatumString(item["userName"]) != "alice" || toDatumString(item["createBy"]) != "alice" ||
		toDatumString(item["updateBy"]) != "alice" || toDatumString(item["createTime"]) != "2026-11-01 09:00:00" {
		t.Fatalf("bookmark pending item metadata = %v", item)
	}
	if _, leaked := item["fileId"]; leaked {
		t.Fatalf("bookmark item must not force exam file fields: %v", item)
	}

	data = examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/pending?keyword=物理", "", nil))
	if total := toDatumInt64(data["total"]); total != 1 || toDatumInt64(examAuditItems(t, data)[0].(map[string]interface{})["bookmarkId"]) != 8102 {
		t.Fatalf("keyword filter = %v, want only 8102", data)
	}
	// keyword/title/fileName 是同一关键词参数的兼容别名；URL 与描述也可检索。
	for _, query := range []string{"title=英语", "keyword=english.example", "fileName=英语"} {
		data = examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/pending?"+query, "", nil))
		if total := toDatumInt64(data["total"]); total != 1 || toDatumInt64(examAuditItems(t, data)[0].(map[string]interface{})["bookmarkId"]) != 8106 {
			t.Fatalf("keyword alias %q = %v, want only 8106", query, data)
		}
	}
	data = examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/pending?keyword=书签描述", "", nil))
	if total := toDatumInt64(data["total"]); total != 3 {
		t.Fatalf("description keyword total = %d, want 3", total)
	}
	data = examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/pending?resourceType=course", "", nil))
	if total := toDatumInt64(data["total"]); total != 2 {
		t.Fatalf("resourceType filter total = %d, want 2", total)
	}
	data = examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/pending?user=alice", "", nil))
	if total := toDatumInt64(data["total"]); total != 2 {
		t.Fatalf("user filter total = %d, want 2", total)
	}
	data = examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/pending?userId="+toDatumString(bobID), "", nil))
	if total := toDatumInt64(data["total"]); total != 1 || toDatumInt64(examAuditItems(t, data)[0].(map[string]interface{})["bookmarkId"]) != 8106 {
		t.Fatalf("exact userId filter = %v, want only bob's 8106", data)
	}
	data = examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/pending?resourceType=course&user=alice", "", nil))
	if total := toDatumInt64(data["total"]); total != 1 || toDatumInt64(examAuditItems(t, data)[0].(map[string]interface{})["bookmarkId"]) != 8101 {
		t.Fatalf("combined filter = %v, want only 8101", data)
	}
	data = examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/pending?page=2&pageSize=2", "", nil))
	items = examAuditItems(t, data)
	if total := toDatumInt64(data["total"]); total != 3 || len(items) != 1 ||
		toDatumInt64(items[0].(map[string]interface{})["bookmarkId"]) != 8101 {
		t.Fatalf("bookmark pagination = %v, want total=3 and page2=[8101]", data)
	}
}

func TestExamBookmarkAuditReportedQueue(t *testing.T) {
	store, db := newDatumAuthStore(t, nil)
	seedDatumUser(t, db, "alice", "secret5", "1", false)
	seedDatumUser(t, db, "bob", "secret5", "1", false)
	seedDatumUser(t, db, "carol", "secret5", "1", false)
	aliceID, bobID, carolID := db.seedUserID("alice"), db.seedUserID("bob"), db.seedUserID("carol")
	seedExamBookmarkAuditRow(db, 8201, aliceID, "被举报书签", "https://report.example.com/8201", "course", "alice", 3)
	oldClosed := seedExamBookmarkAuditReport(db, 8201, bobID, "历史举报", "2", "2026-11-01 10:00:00")
	oldPending := seedExamBookmarkAuditReport(db, 8201, bobID, "旧待处理原因", "0", "2026-11-02 10:00:00")
	latest := seedExamBookmarkAuditReport(db, 8201, carolID, "侵权内容", "0", "2026-11-05 10:00:00")
	seedExamBookmarkAuditRow(db, 8202, aliceID, "无举报但状态3", "https://report.example.com/8202", "course", "alice", 3)
	seedExamBookmarkAuditRow(db, 8203, aliceID, "只有已结案举报", "https://report.example.com/8203", "course", "alice", 3)
	seedExamBookmarkAuditReport(db, 8203, bobID, "已处理举报", "1", "2026-11-03 10:00:00")
	seedExamBookmarkAuditRow(db, 8204, aliceID, "已上架却有pending", "https://report.example.com/8204", "course", "alice", 1)
	seedExamBookmarkAuditReport(db, 8204, bobID, "异常状态举报", "0", "2026-11-03 11:00:00")
	seedExamBookmarkAuditRow(db, 8205, aliceID, "已删除却有待审举报", "https://report.example.com/8205", "course", "alice", 3)
	seedExamBookmarkAuditReport(db, 8205, bobID, "已删除的举报", "0", "2026-11-03 12:00:00")
	db.bookmarks[8205]["del_flag"] = int64(1)
	seedExamBookmarkAuditRow(db, 8206, aliceID, "死链书签", "https://report.example.com/8206", "tool", "alice", 3)
	deadLink := seedExamBookmarkAuditReport(db, 8206, bobID, "死链", "0", "2026-11-04 10:00:00")
	engine := newExamBookmarkAuditEngine(t, store, 1)

	data := examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/reported?page=1&pageSize=10", "", nil))
	if total := toDatumInt64(data["total"]); total != 2 {
		t.Fatalf("bookmark reported total = %d, want 2 (status=3 + pending report only)", total)
	}
	items := examAuditItems(t, data)
	if len(items) != 2 || toDatumInt64(items[0].(map[string]interface{})["bookmarkId"]) != 8201 {
		t.Fatalf("bookmark reported order = %v, want latest report first", items)
	}
	item := examBookmarkAuditItemByID(t, data, 8201)
	if toDatumString(item["kind"]) != "bookmark" || toDatumString(item["title"]) != "被举报书签" ||
		toDatumString(item["url"]) != "https://report.example.com/8201" || toDatumString(item["userName"]) != "alice" ||
		toDatumInt64(item["status"]) != 3 || toDatumInt64(item["userId"]) != aliceID {
		t.Fatalf("bookmark reported item lost bookmark fields: %v", item)
	}
	if toDatumInt64(item["reportId"]) != latest || toDatumString(item["reportReason"]) != "侵权内容" ||
		toDatumString(item["reportResult"]) != "0" || toDatumString(item["reportRemark"]) != "" ||
		toDatumInt64(item["reporterId"]) != carolID || toDatumString(item["reporterName"]) != "carol" ||
		toDatumString(item["reportTime"]) != "2026-11-05 10:00:00" {
		t.Fatalf("bookmark reported item must join latest pending report, got %v (latest=%d oldPending=%d closed=%d)", item, latest, oldPending, oldClosed)
	}
	deletedItem := examBookmarkAuditItemByID(t, data, 8206)
	if toDatumInt64(deletedItem["reportId"]) != deadLink || toDatumString(deletedItem["reporterName"]) != "bob" ||
		toDatumString(deletedItem["reportReason"]) != "死链" {
		t.Fatalf("second reported bookmark = %v", deletedItem)
	}

	data = examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/reported?keyword="+"侵权", "", nil))
	if total := toDatumInt64(data["total"]); total != 1 || toDatumInt64(examAuditItems(t, data)[0].(map[string]interface{})["bookmarkId"]) != 8201 {
		t.Fatalf("reported keyword by reason = %v, want only 8201", data)
	}
	for _, query := range []string{"fileName=死链", "keyword=8206", "title=死链书签"} {
		data = examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/reported?"+query, "", nil))
		if total := toDatumInt64(data["total"]); total != 1 || toDatumInt64(examAuditItems(t, data)[0].(map[string]interface{})["bookmarkId"]) != 8206 {
			t.Fatalf("reported keyword alias %q = %v, want only 8206", query, data)
		}
	}
	data = examAuditData(t, datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/reported?page=2&pageSize=1", "", nil))
	items = examAuditItems(t, data)
	if total := toDatumInt64(data["total"]); total != 2 || len(items) != 1 ||
		toDatumInt64(items[0].(map[string]interface{})["bookmarkId"]) != 8206 {
		t.Fatalf("reported pagination = %v, want total=2 and page2=[8206]", data)
	}
}

func TestExamBookmarkAuditApproveBatchAndApproveUser(t *testing.T) {
	store, db := newDatumAuthStore(t, nil)
	seedDatumUser(t, db, "alice", "secret5", "1", false)
	seedDatumUser(t, db, "bob", "secret5", "1", false)
	aliceID, bobID := db.seedUserID("alice"), db.seedUserID("bob")
	seedExamBookmarkAuditRow(db, 8301, aliceID, "待审1", "https://pending.example.com/8301", "course", "alice", 0)
	seedExamBookmarkAuditRow(db, 8302, aliceID, "待审2", "https://pending.example.com/8302", "course", "alice", 0)
	seedExamBookmarkAuditRow(db, 8303, aliceID, "已通过", "https://approved.example.com/8303", "course", "alice", 1)
	seedExamBookmarkAuditRow(db, 8304, aliceID, "已删除", "https://deleted.example.com/8304", "course", "alice", 0)
	db.bookmarks[8304]["del_flag"] = int64(1)
	seedExamBookmarkAuditRow(db, 8311, bobID, "bob待审1", "https://pending.example.com/8311", "course", "bob", 0)
	seedExamBookmarkAuditRow(db, 8312, bobID, "bob待审2", "https://pending.example.com/8312", "course", "bob", 0)
	seedExamBookmarkAuditRow(db, 8313, bobID, "bob已通过", "https://approved.example.com/8313", "course", "bob", 1)
	seedExamBookmarkAuditRow(db, 8314, bobID, "bob已删除", "https://deleted.example.com/8314", "course", "bob", 0)
	db.bookmarks[8314]["del_flag"] = int64(1)
	engine := newExamBookmarkAuditEngine(t, store, 11)

	data := examAuditData(t, datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/approve", "", map[string]interface{}{
		"bookmarkIds": []int64{8301, 8302, 8302, 8303, 8304, 9999, 0, -1},
	}))
	if approved := toDatumInt64(data["approved"]); approved != 2 {
		t.Fatalf("bookmark batch approved = %d, want 2 (deduplicate and only pending alive rows)", approved)
	}
	for _, id := range []int64{8301, 8302} {
		if toDatumInt64(db.bookmarks[id]["status"]) != 1 || toDatumString(db.bookmarks[id]["update_by"]) != "admin:11" {
			t.Fatalf("bookmark %d after approve = %v", id, db.bookmarks[id])
		}
	}
	if toDatumInt64(db.bookmarks[8303]["status"]) != 1 || toDatumInt64(db.bookmarks[8304]["status"]) != 0 {
		t.Fatalf("approved/deleted bookmarks must not transition: %v / %v", db.bookmarks[8303], db.bookmarks[8304])
	}
	if toDatumInt64(db.bookmarks[8311]["status"]) != 0 || toDatumInt64(db.bookmarks[8312]["status"]) != 0 {
		t.Fatal("batch approve must not touch another uploader's bookmarks")
	}
	if len(db.notifications) != 0 {
		t.Fatalf("approval must not notify: %v", db.notifications)
	}

	tooMany := make([]int64, 201)
	for index := range tooMany {
		tooMany[index] = 8311
	}
	if recorder := datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/approve", "", map[string]interface{}{"bookmarkIds": tooMany}); recorder.Code != http.StatusBadRequest {
		t.Fatalf(">200 bookmark ids status = %d, want 400", recorder.Code)
	}
	if recorder := datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/approve", "", map[string]interface{}{"bookmarkIds": []int64{}}); recorder.Code != http.StatusBadRequest {
		t.Fatalf("empty bookmark ids status = %d, want 400", recorder.Code)
	}

	data = examAuditData(t, datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/approve-user", "", map[string]interface{}{"userId": bobID}))
	if approved := toDatumInt64(data["approved"]); approved != 2 {
		t.Fatalf("bookmark approve-user approved = %d, want 2 (only bob's pending alive rows)", approved)
	}
	for _, id := range []int64{8311, 8312} {
		if toDatumInt64(db.bookmarks[id]["status"]) != 1 || toDatumString(db.bookmarks[id]["update_by"]) != "admin:11" {
			t.Fatalf("bob bookmark %d after approve-user = %v", id, db.bookmarks[id])
		}
	}
	if toDatumInt64(db.bookmarks[8313]["status"]) != 1 || toDatumInt64(db.bookmarks[8314]["status"]) != 0 {
		t.Fatalf("bob approved/deleted bookmarks must not transition: %v / %v", db.bookmarks[8313], db.bookmarks[8314])
	}
	if recorder := datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/approve-user", "", map[string]interface{}{"userId": 0}); recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid approve-user id status = %d, want 400", recorder.Code)
	}

	// 兼容沿用手册文件审核字段名的调用方：bookmarkIds 为空时接受 fileIds 别名。
	seedExamBookmarkAuditRow(db, 8320, aliceID, "别名待审", "https://pending.example.com/8320", "course", "alice", 0)
	data = examAuditData(t, datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/approve", "", map[string]interface{}{"fileIds": []int64{8320}}))
	if toDatumInt64(data["approved"]) != 1 || toDatumInt64(db.bookmarks[8320]["status"]) != 1 {
		t.Fatalf("fileIds compatibility alias did not approve bookmark 8320: %v / %v", data, db.bookmarks[8320])
	}
}

func TestExamBookmarkAuditRejectPendingSendsNotification(t *testing.T) {
	store, db := newDatumAuthStore(t, nil)
	seedDatumUser(t, db, "alice", "secret5", "1", false)
	seedDatumUser(t, db, "bob", "secret5", "1", false)
	aliceID, bobID := db.seedUserID("alice"), db.seedUserID("bob")
	seedExamBookmarkAuditRow(db, 8401, aliceID, "链接失效书签", "https://dead.example.com/8401", "tool", "alice", 0)
	seedExamBookmarkAuditRow(db, 8402, bobID, "用户待审书签", "https://pending.example.com/8402", "course", "bob", 0)
	seedExamBookmarkAuditRow(db, 8403, aliceID, "已通过书签", "https://approved.example.com/8403", "course", "alice", 1)
	engine := newExamBookmarkAuditEngine(t, store, 12)

	for name, body := range map[string]map[string]interface{}{
		"missing reason": {"bookmarkId": 8401},
		"blank reason":   {"bookmarkId": 8401, "reason": "   "},
		"long reason":    {"bookmarkId": 8401, "reason": strings.Repeat("长", 501)},
	} {
		recorder := datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/reject", "", body)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400: %s", name, recorder.Code, recorder.Body.String())
		}
	}
	if recorder := datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/reject", "", map[string]interface{}{"bookmarkId": 0, "reason": "无效"}); recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid bookmarkId status = %d, want 400", recorder.Code)
	}
	if toDatumInt64(db.bookmarks[8401]["status"]) != 0 || len(db.notifications) != 0 {
		t.Fatalf("invalid rejects must not change state or notify: %v / %v", db.bookmarks[8401], db.notifications)
	}

	data := examAuditData(t, datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/reject", "", map[string]interface{}{
		"bookmarkId": 8401, "reason": "  链接已失效，无法访问  ",
	}))
	if toDatumInt64(data["bookmarkId"]) != 8401 || toDatumString(data["decision"]) != "reject" {
		t.Fatalf("bookmark reject data = %v", data)
	}
	if toDatumInt64(db.bookmarks[8401]["status"]) != 2 || toDatumString(db.bookmarks[8401]["update_by"]) != "admin:12" {
		t.Fatalf("bookmark after pending reject = %v", db.bookmarks[8401])
	}
	if toDatumInt64(db.bookmarks[8402]["status"]) != 0 {
		t.Fatal("reject must only affect the selected bookmark")
	}
	if len(db.notifications) != 1 {
		t.Fatalf("pending reject notifications = %d, want 1: %v", len(db.notifications), db.notifications)
	}
	note := db.notifications[0]
	if toDatumString(note["notify_type"]) != "4" ||
		toDatumString(note["title"]) != "您的书签《链接失效书签》未通过审核" ||
		toDatumString(note["content"]) != "链接已失效，无法访问" ||
		toDatumInt64(note["upload_user_id"]) != aliceID ||
		toDatumInt64(note["material_id"]) != 8401+examBookmarkAuditMaterialIDOffset {
		t.Fatalf("pending reject notification = %v", note)
	}
	if db.users["alice"].Status != "1" {
		t.Fatalf("rejecting a pending bookmark must not ban uploader: %q", db.users["alice"].Status)
	}

	for _, id := range []int64{8401, 8403, 999999} {
		recorder := datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/reject", "", map[string]interface{}{"bookmarkId": id, "reason": "不应再拒绝"})
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("reject non-pending bookmark %d status = %d, want 404: %s", id, recorder.Code, recorder.Body.String())
		}
	}
	if len(db.notifications) != 1 {
		t.Fatalf("state-conflict rejects must not emit extra notifications: %v", db.notifications)
	}
}

func TestExamBookmarkAuditReviewRejectSettlesAllPendingReports(t *testing.T) {
	store, db := newDatumAuthStore(t, nil)
	seedDatumUser(t, db, "alice", "secret5", "1", false)
	seedDatumUser(t, db, "bob", "secret5", "1", false)
	seedDatumUser(t, db, "carol", "secret5", "1", false)
	aliceID, bobID, carolID := db.seedUserID("alice"), db.seedUserID("bob"), db.seedUserID("carol")
	seedExamBookmarkAuditRow(db, 8501, aliceID, "被举报属实书签", "https://reported.example.com/8501", "entertainment", "alice", 3)
	closed := seedExamBookmarkAuditReport(db, 8501, bobID, "历史举报", "2", "2026-11-01 10:00:00")
	db.bookmarkReports[0]["remark"] = "历史结论"
	db.bookmarkReports[0]["update_by"] = "admin:old"
	db.bookmarkReports[0]["update_time"] = "2026-10-31 10:00:00"
	first := seedExamBookmarkAuditReport(db, 8501, bobID, "举报原因一", "0", "2026-11-02 10:00:00")
	second := seedExamBookmarkAuditReport(db, 8501, carolID, "举报原因二", "0", "2026-11-03 10:00:00")
	engine := newExamBookmarkAuditEngine(t, store, 20)

	if recorder := datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/audit", "", map[string]interface{}{
		"bookmarkId": 8501, "decision": "maybe", "reason": "结论非法",
	}); recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid decision status = %d, want 400", recorder.Code)
	}
	if recorder := datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/audit", "", map[string]interface{}{
		"bookmarkId": 8501, "decision": "reject",
	}); recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing review reason status = %d, want 400", recorder.Code)
	}
	if toDatumInt64(db.bookmarks[8501]["status"]) != 3 ||
		toDatumString(examBookmarkAuditReportByID(t, db, first)["result"]) != "0" ||
		toDatumString(examBookmarkAuditReportByID(t, db, second)["result"]) != "0" ||
		len(db.notifications) != 0 {
		t.Fatal("invalid review request must leave bookmark, reports and notifications untouched")
	}

	data := examAuditData(t, datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/audit", "", map[string]interface{}{
		"bookmarkId": 8501, "decision": "reject", "reason": "  经复核侵权属实  ",
	}))
	if toDatumInt64(data["bookmarkId"]) != 8501 || toDatumString(data["decision"]) != "reject" {
		t.Fatalf("bookmark review reject data = %v", data)
	}
	if _, present := data["bannedUserId"]; present {
		t.Fatalf("bannedUserId must be absent when banUser is false: %v", data)
	}
	if toDatumInt64(db.bookmarks[8501]["status"]) != 2 || toDatumString(db.bookmarks[8501]["update_by"]) != "admin:20" {
		t.Fatalf("bookmark after review reject = %v", db.bookmarks[8501])
	}
	for _, reportID := range []int64{first, second} {
		report := examBookmarkAuditReportByID(t, db, reportID)
		if toDatumString(report["result"]) != "1" || toDatumString(report["remark"]) != "经复核侵权属实" ||
			toDatumString(report["update_by"]) != "admin:20" {
			t.Fatalf("pending report %d must settle as confirmed with reviewer and reason: %v", reportID, report)
		}
	}
	if old := examBookmarkAuditReportByID(t, db, closed); toDatumString(old["result"]) != "2" ||
		toDatumString(old["update_by"]) != "admin:old" || toDatumString(old["remark"]) != "历史结论" {
		t.Fatalf("already-closed report must not be rewritten: %v", old)
	}
	if len(db.notifications) != 1 {
		t.Fatalf("review reject notifications = %d, want 1: %v", len(db.notifications), db.notifications)
	}
	note := db.notifications[0]
	if toDatumString(note["notify_type"]) != "4" ||
		toDatumString(note["title"]) != "您的书签《被举报属实书签》因举报属实已下架" ||
		toDatumString(note["content"]) != "经复核侵权属实" ||
		toDatumInt64(note["upload_user_id"]) != aliceID ||
		toDatumInt64(note["material_id"]) != 8501+examBookmarkAuditMaterialIDOffset {
		t.Fatalf("review reject notification = %v", note)
	}
	if db.users["alice"].Status != "1" {
		t.Fatalf("uploader must remain active unless banUser=true, got %q", db.users["alice"].Status)
	}

	if recorder := datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/audit", "", map[string]interface{}{
		"bookmarkId": 8501, "decision": "reject", "reason": "重复复审",
	}); recorder.Code != http.StatusNotFound {
		t.Fatalf("re-review taken-down bookmark status = %d, want 404: %s", recorder.Code, recorder.Body.String())
	}
	if len(db.notifications) != 1 || toDatumInt64(db.bookmarks[8501]["status"]) != 2 {
		t.Fatal("re-review after final state must not emit notifications or change status")
	}
}

func TestExamBookmarkAuditReviewApproveRestoresAndValidatesBan(t *testing.T) {
	store, db := newDatumAuthStore(t, nil)
	seedDatumUser(t, db, "alice", "secret5", "1", false)
	seedDatumUser(t, db, "bob", "secret5", "1", false)
	seedDatumUser(t, db, "carol", "secret5", "1", false)
	aliceID, bobID, carolID := db.seedUserID("alice"), db.seedUserID("bob"), db.seedUserID("carol")
	seedExamBookmarkAuditRow(db, 8601, aliceID, "被误报书签", "https://innocent.example.com/8601", "course", "alice", 3)
	first := seedExamBookmarkAuditReport(db, 8601, bobID, "误报一", "0", "2026-11-02 10:00:00")
	second := seedExamBookmarkAuditReport(db, 8601, carolID, "误报二", "0", "2026-11-03 10:00:00")
	seedExamBookmarkAuditRow(db, 8602, aliceID, "状态3无举报", "https://noreport.example.com/8602", "course", "alice", 3)
	engine := newExamBookmarkAuditEngine(t, store, 21)

	// banUser 只允许随举报属实的 reject 提交；approve+ban 必须整体拒绝。
	if recorder := datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/audit", "", map[string]interface{}{
		"bookmarkId": 8601, "decision": "approve", "reason": "误报恢复", "banUser": true,
	}); recorder.Code != http.StatusBadRequest {
		t.Fatalf("approve+ban status = %d, want 400: %s", recorder.Code, recorder.Body.String())
	}
	if toDatumInt64(db.bookmarks[8601]["status"]) != 3 || db.users["alice"].Status != "1" ||
		toDatumString(examBookmarkAuditReportByID(t, db, first)["result"]) != "0" ||
		toDatumString(examBookmarkAuditReportByID(t, db, second)["result"]) != "0" || len(db.notifications) != 0 {
		t.Fatal("approve+ban rejection must not change bookmark, reports, uploader or notifications")
	}
	if recorder := datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/audit", "", map[string]interface{}{
		"bookmarkId": 8602, "decision": "approve", "reason": "误报恢复",
	}); recorder.Code != http.StatusBadRequest {
		t.Fatalf("reported status without pending report status = %d, want 400: %s", recorder.Code, recorder.Body.String())
	}
	if recorder := datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/audit", "", map[string]interface{}{
		"bookmarkId": 999999, "decision": "approve", "reason": "不存在",
	}); recorder.Code != http.StatusNotFound {
		t.Fatalf("missing bookmark review status = %d, want 404", recorder.Code)
	}

	data := examAuditData(t, datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/audit", "", map[string]interface{}{
		"bookmarkId": 8601, "decision": "approve", "reason": "  经复核举报不属实  ",
	}))
	if toDatumInt64(data["bookmarkId"]) != 8601 || toDatumString(data["decision"]) != "approve" {
		t.Fatalf("bookmark review approve data = %v", data)
	}
	if toDatumInt64(db.bookmarks[8601]["status"]) != 1 || toDatumString(db.bookmarks[8601]["update_by"]) != "admin:21" {
		t.Fatalf("bookmark after review approve = %v", db.bookmarks[8601])
	}
	for _, reportID := range []int64{first, second} {
		report := examBookmarkAuditReportByID(t, db, reportID)
		if toDatumString(report["result"]) != "2" || toDatumString(report["remark"]) != "经复核举报不属实" ||
			toDatumString(report["update_by"]) != "admin:21" {
			t.Fatalf("pending report %d must settle as dismissed with reviewer and reason: %v", reportID, report)
		}
	}
	if len(db.notifications) != 0 {
		t.Fatalf("not-guilty review must not notify uploader: %v", db.notifications)
	}
	if db.users["alice"].Status != "1" {
		t.Fatalf("not-guilty review must keep uploader active: %q", db.users["alice"].Status)
	}
	if recorder := datumJSON(t, engine, http.MethodGet, "/exam-file-audit/bookmark/reported", "", nil); toDatumInt64(examAuditData(t, recorder)["total"]) != 0 {
		t.Fatalf("reported queue must drop restored bookmark: %s", recorder.Body.String())
	}
}

func TestExamBookmarkAuditReviewRejectWithBanReusesUploaderBan(t *testing.T) {
	store, db := newDatumAuthStore(t, nil)
	seedDatumUser(t, db, "alice", "secret5", "1", false)
	seedDatumUser(t, db, "bob", "secret5", "1", false)
	aliceID, bobID := db.seedUserID("alice"), db.seedUserID("bob")
	seedExamBookmarkAuditRow(db, 8701, aliceID, "恶意链接书签", "https://malicious.example.com/8701", "other", "alice", 3)
	reportID := seedExamBookmarkAuditReport(db, 8701, bobID, "诱导诈骗", "0", "2026-11-02 10:00:00")
	engine := newExamBookmarkAuditEngine(t, store, 30)

	data := examAuditData(t, datumJSON(t, engine, http.MethodPost, "/exam-file-audit/bookmark/audit", "", map[string]interface{}{
		"bookmarkId": 8701, "decision": "reject", "reason": "确认诈骗，予以下架", "banUser": true,
	}))
	if toDatumInt64(data["bannedUserId"]) != aliceID || toDatumString(data["decision"]) != "reject" {
		t.Fatalf("ban review data = %v, want bannedUserId=%d", data, aliceID)
	}
	if toDatumInt64(db.bookmarks[8701]["status"]) != 2 || toDatumString(db.bookmarks[8701]["update_by"]) != "admin:30" {
		t.Fatalf("banned bookmark status = %v", db.bookmarks[8701])
	}
	if report := examBookmarkAuditReportByID(t, db, reportID); toDatumString(report["result"]) != "1" ||
		toDatumString(report["remark"]) != "确认诈骗，予以下架" || toDatumString(report["update_by"]) != "admin:30" {
		t.Fatalf("banned bookmark report = %v", report)
	}
	if db.users["alice"].Status != "0" {
		t.Fatalf("uploader status = %q, want 0 (banned through shared G-1 logic)", db.users["alice"].Status)
	}
	if len(db.notifications) != 1 || toDatumInt64(db.notifications[0]["upload_user_id"]) != aliceID ||
		toDatumString(db.notifications[0]["content"]) != "确认诈骗，予以下架" {
		t.Fatalf("banned bookmark review notifications = %v", db.notifications)
	}
}
