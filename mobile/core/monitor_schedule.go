package mobilecore

import (
	"sync"
	"time"

	"aipanyi/backend/db"
	"aipanyi/backend/logger"
	"aipanyi/backend/marketcal"
	"aipanyi/backend/models"
	planpkg "aipanyi/backend/plans"
)

var (
	scheduleMu      sync.Mutex
	schedulePending bool
	scheduleDirty   bool
)

func scheduleMonitorRefresh() {
	if db.Dao == nil {
		return
	}
	scheduleMu.Lock()
	if schedulePending {
		scheduleDirty = true
		scheduleMu.Unlock()
		return
	}
	schedulePending = true
	scheduleMu.Unlock()

	go func() {
		for {
			refreshMonitorSchedule()
			scheduleMu.Lock()
			if !scheduleDirty {
				schedulePending = false
				scheduleMu.Unlock()
				return
			}
			scheduleDirty = false
			scheduleMu.Unlock()
		}
	}()
}

func enabledAlertMarkets() ([]string, error) {
	var markets []string
	err := db.Dao.Model(&priceAlert{}).
		Where("enabled = ?", true).
		Select("DISTINCT market").
		Pluck("market", &markets).Error
	if err != nil {
		return nil, err
	}
	// 计划的量化情景同样需要后台服务在对应市场时段运行：即使没有启用的提醒，
	// 只要有待执行的计划，也要把它的市场纳入监控窗口。
	var planCodes []string
	if err := db.Dao.Model(&models.DailyOperationPlan{}).
		Where("enable_alert = ? AND status IN ?", true, []string{"pending", "executing"}).
		Select("DISTINCT stock_code").
		Pluck("stock_code", &planCodes).Error; err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(markets))
	for _, market := range markets {
		seen[market] = true
	}
	for _, code := range planCodes {
		market := marketOf(code)
		if market == "" || seen[market] {
			continue
		}
		seen[market] = true
		markets = append(markets, market)
	}
	return markets, nil
}

func refreshMonitorSchedule() {
	now := time.Now()
	if expired, err := planpkg.ExpireOverduePlans(db.Dao, now); err != nil {
		logger.SugaredLogger.Warnf("mobile: expire overdue plans failed: %v", err)
	} else if expired > 0 {
		logger.SugaredLogger.Infof("mobile: expired overdue plans count=%d", expired)
	}
	markets, err := enabledAlertMarkets()
	if err != nil {
		logger.SugaredLogger.Errorf("mobile: list enabled alert markets failed: %v", err)
		return
	}
	if len(markets) == 0 {
		sendMonitorSchedule(0, 0, 0)
		logger.SugaredLogger.Info("mobile: monitor schedule cleared (no enabled alerts)")
		return
	}

	current, ok := marketcal.NextMonitorWindow(markets, now)
	if !ok {
		sendMonitorSchedule(0, 0, 0)
		logger.SugaredLogger.Infof("mobile: monitor schedule cleared (no window) markets=%v", markets)
		return
	}

	var nextStart int64
	if next, ok := marketcal.NextMonitorWindowAfter(markets, current.End); ok {
		nextStart = next.Start.UnixMilli()
	}

	sendMonitorSchedule(current.Start.UnixMilli(), current.End.UnixMilli(), nextStart)
	logger.SugaredLogger.Infof(
		"mobile: monitor schedule markets=%v start=%s end=%s next=%s",
		markets,
		formatScheduleTime(current.Start.UnixMilli()),
		formatScheduleTime(current.End.UnixMilli()),
		formatScheduleTime(nextStart),
	)
}

func formatScheduleTime(ms int64) string {
	if ms <= 0 {
		return "-"
	}
	return time.UnixMilli(ms).In(time.Local).Format("2006-01-02 15:04:05")
}
