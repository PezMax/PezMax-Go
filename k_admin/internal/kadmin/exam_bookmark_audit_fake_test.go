package kadmin

import (
	"sort"
	"strings"
)

// examBookmarkAuditWhereArgs mirrors the placeholder order shared by the
// bookmark pending/reported COUNT and SELECT queries. The SELECT adds
// LIMIT/OFFSET at the end, so callers only read the leading filter arguments.
func examBookmarkAuditWhereArgs(query string, args []interface{}) (keyword, resourceType string, exactUserID int64, user string) {
	idx := 0
	if strings.Contains(query, "b.title ILIKE ?") {
		if idx < len(args) {
			keyword = strings.ToLower(strings.Trim(toDatumString(args[idx]), "%"))
		}
		idx += 3
	}
	if strings.Contains(query, "b.resource_type = ?") {
		if idx < len(args) {
			resourceType = toDatumString(args[idx])
		}
		idx++
	}
	if strings.Contains(query, "AND b.user_id = ?") {
		if idx < len(args) {
			exactUserID = toDatumInt64(args[idx])
		}
		idx++
	}
	if strings.Contains(query, "CAST(b.user_id AS TEXT) = ?") {
		if idx < len(args) {
			user = toDatumString(args[idx])
		}
	}
	return keyword, resourceType, exactUserID, user
}

func fakeBookmarkContainsFold(text, keyword string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(keyword))
}

func (f *fakeDatumDB) examBookmarkAuditDisplayName(bookmark map[string]interface{}) string {
	if user := f.findUserByID(toDatumInt64(bookmark["user_id"])); user != nil && user.UserName != "" {
		return user.UserName
	}
	return toDatumString(bookmark["create_by"])
}

func (f *fakeDatumDB) matchExamBookmarkAuditPending(query string, args []interface{}) []map[string]interface{} {
	keyword, resourceType, exactUserID, user := examBookmarkAuditWhereArgs(query, args)
	rows := []map[string]interface{}{}
	for _, bookmark := range f.bookmarks {
		if toDatumInt64(bookmark["status"]) != 0 || toDatumInt64(bookmark["del_flag"]) != 0 {
			continue
		}
		if keyword != "" &&
			!fakeBookmarkContainsFold(toDatumString(bookmark["title"]), keyword) &&
			!fakeBookmarkContainsFold(toDatumString(bookmark["url"]), keyword) &&
			!fakeBookmarkContainsFold(toDatumString(bookmark["description"]), keyword) {
			continue
		}
		if resourceType != "" && toDatumString(bookmark["resource_type"]) != resourceType {
			continue
		}
		if exactUserID > 0 && toDatumInt64(bookmark["user_id"]) != exactUserID {
			continue
		}
		if user != "" {
			owner := f.findUserByID(toDatumInt64(bookmark["user_id"]))
			userName := ""
			if owner != nil {
				userName = owner.UserName
			}
			if toDatumString(bookmark["user_id"]) != user &&
				!fakeBookmarkContainsFold(toDatumString(bookmark["create_by"]), user) &&
				!fakeBookmarkContainsFold(userName, user) {
				continue
			}
		}
		row := map[string]interface{}{}
		for key, value := range bookmark {
			row[key] = value
		}
		row["bookmark_id"] = bookmark["id"]
		row["display_name"] = f.examBookmarkAuditDisplayName(bookmark)
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		left, right := toDatumString(rows[i]["create_time"]), toDatumString(rows[j]["create_time"])
		if left != right {
			return left > right
		}
		return toDatumInt64(rows[i]["id"]) > toDatumInt64(rows[j]["id"])
	})
	return rows
}

func (f *fakeDatumDB) matchExamBookmarkAuditReported(query string, args []interface{}) []map[string]interface{} {
	keyword, _, _, _ := examBookmarkAuditWhereArgs(query, args)
	rows := []map[string]interface{}{}
	for _, bookmark := range f.bookmarks {
		bookmarkID := toDatumInt64(bookmark["id"])
		if toDatumInt64(bookmark["status"]) != 3 || toDatumInt64(bookmark["del_flag"]) != 0 {
			continue
		}
		pending := []map[string]interface{}{}
		for _, report := range f.bookmarkReports {
			if toDatumInt64(report["bookmark_id"]) == bookmarkID && toDatumString(report["result"]) == "0" {
				pending = append(pending, report)
			}
		}
		if len(pending) == 0 {
			continue
		}
		sort.Slice(pending, func(i, j int) bool {
			return toDatumInt64(pending[i]["report_id"]) > toDatumInt64(pending[j]["report_id"])
		})
		report := pending[0]
		if keyword != "" &&
			!fakeBookmarkContainsFold(toDatumString(bookmark["title"]), keyword) &&
			!fakeBookmarkContainsFold(toDatumString(bookmark["url"]), keyword) &&
			!fakeBookmarkContainsFold(toDatumString(report["reason"]), keyword) {
			continue
		}
		row := map[string]interface{}{}
		for key, value := range bookmark {
			row[key] = value
		}
		reporterID := toDatumInt64(report["user_id"])
		reporterName := toDatumString(reporterID)
		if reporter := f.findUserByID(reporterID); reporter != nil && reporter.UserName != "" {
			reporterName = reporter.UserName
		}
		row["bookmark_id"] = bookmarkID
		row["display_name"] = f.examBookmarkAuditDisplayName(bookmark)
		row["report_id"] = report["report_id"]
		row["report_reason"] = report["reason"]
		row["report_result"] = report["result"]
		row["report_remark"] = report["remark"]
		row["reporter_id"] = reporterID
		row["reporter_name"] = reporterName
		row["report_time"] = report["create_time"]
		row["report_update_by"] = report["update_by"]
		row["report_update_time"] = report["update_time"]
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		left, right := toDatumString(rows[i]["report_time"]), toDatumString(rows[j]["report_time"])
		if left != right {
			return left > right
		}
		return toDatumInt64(rows[i]["bookmark_id"]) > toDatumInt64(rows[j]["bookmark_id"])
	})
	return rows
}
