package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const homesteadSchemaSQL = `
CREATE TABLE IF NOT EXISTS companion_persona_bonds (
  persona_id TEXT PRIMARY KEY,
  affinity_points INTEGER NOT NULL DEFAULT 0 CHECK (affinity_points >= 0),
  checkin_streak INTEGER NOT NULL DEFAULT 0 CHECK (checkin_streak >= 0),
  last_checkin_date TEXT NOT NULL DEFAULT '',
  daily_chat_points INTEGER NOT NULL DEFAULT 0 CHECK (daily_chat_points >= 0),
  daily_interact_points INTEGER NOT NULL DEFAULT 0 CHECK (daily_interact_points >= 0),
  daily_points_date TEXT NOT NULL DEFAULT '',
  total_checkins INTEGER NOT NULL DEFAULT 0 CHECK (total_checkins >= 0),
  total_chats INTEGER NOT NULL DEFAULT 0 CHECK (total_chats >= 0),
  total_interactions INTEGER NOT NULL DEFAULT 0 CHECK (total_interactions >= 0),
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS companion_homestead_rooms (
  persona_id TEXT PRIMARY KEY,
  room_name TEXT NOT NULL DEFAULT '',
  backdrop_id TEXT NOT NULL DEFAULT 'bg_starry_loft',
  window_id TEXT NOT NULL DEFAULT 'win_city_stars',
  lighting_id TEXT NOT NULL DEFAULT 'light_amber_lamp',
  furniture_id TEXT NOT NULL DEFAULT 'furn_wood_desk',
  decor_id TEXT NOT NULL DEFAULT 'decor_fairy_lights',
  ambience_id TEXT NOT NULL DEFAULT 'amb_stardust',
  custom_note TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS companion_homestead_unlocks (
  persona_id TEXT NOT NULL,
  item_id TEXT NOT NULL,
  source TEXT NOT NULL DEFAULT 'starter',
  unlocked_at TEXT NOT NULL,
  PRIMARY KEY (persona_id, item_id)
);

CREATE TABLE IF NOT EXISTS companion_workshop_items (
  id TEXT PRIMARY KEY,
  slot TEXT NOT NULL,
  name TEXT NOT NULL,
  tagline TEXT NOT NULL DEFAULT '',
  author TEXT NOT NULL DEFAULT '官方工坊',
  rarity TEXT NOT NULL DEFAULT '精选',
  preview_json TEXT NOT NULL DEFAULT '{}',
  tags_json TEXT NOT NULL DEFAULT '[]',
  downloads INTEGER NOT NULL DEFAULT 0 CHECK (downloads >= 0),
  is_custom INTEGER NOT NULL DEFAULT 0 CHECK (is_custom IN (0, 1)),
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_workshop_items_slot
  ON companion_workshop_items(slot, is_custom DESC, downloads DESC);
`

type homesteadMaterialItem struct {
	ID            string         `json:"id"`
	Slot          string         `json:"slot"` // backdrop | window | lighting | furniture | decor | ambience
	Name          string         `json:"name"`
	Tagline       string         `json:"tagline"`
	Author        string         `json:"author"`
	Rarity        string         `json:"rarity"` // 初始 | 亲密解锁 | 工坊精选 | 玩家自创
	RequiredLevel int            `json:"requiredLevel"`
	WorkshopFree  bool           `json:"workshopFree"`
	Preview       map[string]any `json:"preview"`
	Tags          []string       `json:"tags"`
	Downloads     int            `json:"downloads"`
	IsCustom      bool           `json:"isCustom"`
	Unlocked      bool           `json:"unlocked"`
	UnlockSource  string         `json:"unlockSource,omitempty"`
}

type homesteadBondRecord struct {
	PersonaID           string `json:"personaId"`
	PersonaName         string `json:"personaName,omitempty"`
	AffinityPoints      int    `json:"affinityPoints"`
	Level               int    `json:"level"`
	StageTitle          string `json:"stageTitle"`
	LevelMinPoints      int    `json:"levelMinPoints"`
	NextLevelPoints     int    `json:"nextLevelPoints"`
	ProgressPct         int    `json:"progressPct"`
	CheckinStreak       int    `json:"checkinStreak"`
	LastCheckinDate     string `json:"lastCheckinDate"`
	CheckedInToday      bool   `json:"checkedInToday"`
	DailyChatPoints     int    `json:"dailyChatPoints"`
	DailyChatCap        int    `json:"dailyChatCap"`
	DailyInteractPoints int    `json:"dailyInteractPoints"`
	DailyInteractCap    int    `json:"dailyInteractCap"`
	TotalCheckins       int    `json:"totalCheckins"`
	TotalChats          int    `json:"totalChats"`
	TotalInteractions   int    `json:"totalInteractions"`
	UpdatedAt           string `json:"updatedAt"`
}

type homesteadRoomRecord struct {
	PersonaID   string `json:"personaId"`
	RoomName    string `json:"roomName"`
	BackdropID  string `json:"backdropId"`
	WindowID    string `json:"windowId"`
	LightingID  string `json:"lightingId"`
	FurnitureID string `json:"furnitureId"`
	DecorID     string `json:"decorId"`
	AmbienceID  string `json:"ambienceId"`
	CustomNote  string `json:"customNote"`
	UpdatedAt   string `json:"updatedAt"`
}

const (
	homesteadDailyChatCap       = 80
	homesteadChatPointsPerTurn  = 8
	homesteadDailyInteractCap   = 40
	homesteadInteractPointsOnce = 10
	homesteadCheckinBasePoints  = 25
)

type bondLevelDef struct {
	Level     int
	MinPoints int
	Title     string
}

var homesteadBondLevels = []bondLevelDef{
	{Level: 1, MinPoints: 0, Title: "初遇新邻"},
	{Level: 2, MinPoints: 50, Title: "熟络聊友"},
	{Level: 3, MinPoints: 130, Title: "贴心拍档"},
	{Level: 4, MinPoints: 250, Title: "默契知己"},
	{Level: 5, MinPoints: 420, Title: "专属归处"},
	{Level: 6, MinPoints: 650, Title: "心有灵犀"},
	{Level: 7, MinPoints: 950, Title: "星辰同住"},
	{Level: 8, MinPoints: 1350, Title: "朝夕相伴"},
}

func computeHomesteadBondLevel(points int) (level int, title string, minPts int, nextPts int, progressPct int) {
	if points < 0 {
		points = 0
	}
	cur := homesteadBondLevels[0]
	next := homesteadBondLevels[len(homesteadBondLevels)-1]
	for i, def := range homesteadBondLevels {
		if points >= def.MinPoints {
			cur = def
			if i+1 < len(homesteadBondLevels) {
				next = homesteadBondLevels[i+1]
			} else {
				next = bondLevelDef{Level: def.Level, MinPoints: def.MinPoints, Title: def.Title}
			}
		}
	}
	if next.MinPoints <= cur.MinPoints {
		return cur.Level, cur.Title, cur.MinPoints, cur.MinPoints, 100
	}
	span := next.MinPoints - cur.MinPoints
	pct := ((points - cur.MinPoints) * 100) / span
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return cur.Level, cur.Title, cur.MinPoints, next.MinPoints, pct
}

func homesteadTodayDate(now time.Time) string {
	loc := time.FixedZone("CST", 8*3600)
	return now.In(loc).Format("2006-01-02")
}

func homesteadYesterdayDate(now time.Time) string {
	loc := time.FixedZone("CST", 8*3600)
	return now.In(loc).AddDate(0, 0, -1).Format("2006-01-02")
}

func isValidHomesteadSlot(slot string) bool {
	switch strings.TrimSpace(slot) {
	case "backdrop", "window", "lighting", "furniture", "decor", "ambience":
		return true
	default:
		return false
	}
}

// builtinHomesteadCatalogItems 定义一批精心设计的固定装扮材料（6 槽位 × 4~5 件 = 28 件）：
// 既可随独立角色亲密度阶梯解锁，也允许在创意工坊里直接一键领取并装进房间。
var builtinHomesteadCatalogItems = []homesteadMaterialItem{
		// 1. 房间基调 (backdrop)
		{
			ID: "bg_starry_loft", Slot: "backdrop", Name: "星夜阁楼", Tagline: "深蓝夜空与柔雾星光交织的静谧阁楼",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"bg": "linear-gradient(180deg, #0d1323 0%, #16203a 52%, #1d2740 100%)", "accent": "#7aa7ff", "wallPattern": "stars", "floor": "#121829"},
			Tags:    []string{"夜景", "静谧", "默认"}, Downloads: 1280,
		},
		{
			ID: "bg_warm_cottage", Slot: "backdrop", Name: "晨光木屋", Tagline: "温润原木墙面与奶油日光斜洒的治愈小屋",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"bg": "linear-gradient(180deg, #2d2119 0%, #443124 54%, #2e2018 100%)", "accent": "#f5b878", "wallPattern": "wood", "floor": "#241912"},
			Tags:    []string{"温暖", "原木", "治愈"}, Downloads: 960,
		},
		{
			ID: "bg_modern_loft", Slot: "backdrop", Name: "明亮现代公寓", Tagline: "通透全景落地窗与浅色水磨石地面的极简现代寓所",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"bg": "linear-gradient(180deg, #e7edf5 0%, #f4f6f9 54%, #dfe6ee 100%)", "accent": "#4b83c3", "wallPattern": "modern_loft", "floor": "#d7d4cd"},
			Tags:    []string{"现代", "明亮", "落地窗"}, Downloads: 1050,
		},
		{
			ID: "bg_rain_conservatory", Slot: "backdrop", Name: "雨后玻璃花房", Tagline: "墨绿植物与朦胧雨雾映照的秘密玻璃温室",
			Author: "Nisoo 工坊", Rarity: "亲密解锁", RequiredLevel: 2, WorkshopFree: true,
			Preview: map[string]any{"bg": "linear-gradient(180deg, #0f201e 0%, #193532 52%, #122624 100%)", "accent": "#6ee7c8", "wallPattern": "botanical", "floor": "#0d1b1a"},
			Tags:    []string{"花房", "雨天", "松弛"}, Downloads: 842,
		},
		{
			ID: "bg_sakura_tatami", Slot: "backdrop", Name: "樱落和室", Tagline: "绯樱轻风与淡绯木格栅营造的温柔和风居所",
			Author: "Nisoo 工坊", Rarity: "亲密解锁", RequiredLevel: 3, WorkshopFree: true,
			Preview: map[string]any{"bg": "linear-gradient(180deg, #241524 0%, #3a2034 52%, #241621 100%)", "accent": "#f9a8d4", "wallPattern": "shoji", "floor": "#1f131c"},
			Tags:    []string{"樱花", "和室", "浪漫"}, Downloads: 1120,
		},
		{
			ID: "bg_cyber_penthouse", Slot: "backdrop", Name: "极光赛博舱", Tagline: "全景落地玻璃外的霓虹天际与冰蓝极客光带",
			Author: "创意工坊精选", Rarity: "工坊精选", RequiredLevel: 4, WorkshopFree: true,
			Preview: map[string]any{"bg": "linear-gradient(180deg, #090e1c 0%, #131c38 52%, #1a1130 100%)", "accent": "#38bdf8", "wallPattern": "grid", "floor": "#090d18"},
			Tags:    []string{"赛博", "极客", "高空"}, Downloads: 735,
		},

		// 2. 窗外风景 (window)
		{
			ID: "win_city_stars", Slot: "window", Name: "繁星都市窗", Tagline: "远方万家灯火与半轮弯月静静陪夜",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"sky": "linear-gradient(180deg, #0b1429 0%, #1e315c 100%)", "motif": "city_moon", "glow": "#93c5fd"},
			Tags:    []string{"夜景", "城市"}, Downloads: 1090,
		},
		{
			ID: "win_rainy_courtyard", Slot: "window", Name: "细雨竹影窗", Tagline: "青竹摇曳与细雨斜打玻璃的清凉意境",
			Author: "Nisoo 工坊", Rarity: "亲密解锁", RequiredLevel: 2, WorkshopFree: true,
			Preview: map[string]any{"sky": "linear-gradient(180deg, #132c2c 0%, #244a47 100%)", "motif": "rain_bamboo", "glow": "#5eead4"},
			Tags:    []string{"细雨", "竹影"}, Downloads: 688,
		},
		{
			ID: "win_ocean_sunset", Slot: "window", Name: "橘海落日窗", Tagline: "橘粉晚霞铺满整片海面与温柔海浪",
			Author: "Nisoo 工坊", Rarity: "亲密解锁", RequiredLevel: 3, WorkshopFree: true,
			Preview: map[string]any{"sky": "linear-gradient(180deg, #4b243f 0%, #d97757 62%, #f7b267 100%)", "motif": "sunset_sea", "glow": "#fdba74"},
			Tags:    []string{"海边", "日落", "治愈"}, Downloads: 1340,
		},
		{
			ID: "win_aurora_pine", Slot: "window", Name: "极光雪松天窗", Tagline: "北境雪夜里流动的翡翠极光与静谧松林",
			Author: "创意工坊精选", Rarity: "工坊精选", RequiredLevel: 5, WorkshopFree: true,
			Preview: map[string]any{"sky": "linear-gradient(180deg, #071925 0%, #0f4c45 55%, #1d2d4e 100%)", "motif": "aurora", "glow": "#34d399"},
			Tags:    []string{"极光", "雪夜", "限定"}, Downloads: 912,
		},

		// 3. 灯光氛围 (lighting)
		{
			ID: "light_amber_lamp", Slot: "lighting", Name: "琥珀阅读灯", Tagline: "2700K 暖橘柔光，像深夜桌角亮着的小灯",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"color": "rgba(251, 191, 108, 0.26)", "rim": "#fbbf6c", "style": "warm_lamp"},
			Tags:    []string{"暖光", "阅读"}, Downloads: 1180,
		},
		{
			ID: "light_moon_wash", Slot: "lighting", Name: "月白柔光漫射", Tagline: "清透柔和的银白月光，显得皮肤与发丝通透",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"color": "rgba(186, 220, 255, 0.22)", "rim": "#bae6fd", "style": "moonlight"},
			Tags:    []string{"清透", "月光"}, Downloads: 890,
		},
		{
			ID: "light_sunset_halo", Slot: "lighting", Name: "落日氛围灯", Tagline: "珊瑚粉与蜜桃金晕染的浪漫日落光环",
			Author: "Nisoo 工坊", Rarity: "亲密解锁", RequiredLevel: 2, WorkshopFree: true,
			Preview: map[string]any{"color": "rgba(251, 146, 168, 0.28)", "rim": "#fb92a8", "style": "sunset_halo"},
			Tags:    []string{"氛围灯", "浪漫"}, Downloads: 1025,
		},
		{
			ID: "light_neon_prism", Slot: "lighting", Name: "霓虹棱镜灯带", Tagline: "青紫双色极客灯带，带出潮酷未来质感",
			Author: "创意工坊精选", Rarity: "工坊精选", RequiredLevel: 4, WorkshopFree: true,
			Preview: map[string]any{"color": "rgba(56, 189, 248, 0.26)", "rim": "#a78bfa", "style": "neon_prism"},
			Tags:    []string{"灯带", "酷感"}, Downloads: 650,
		},

		// 4. 室内家具 (furniture)
		{
			ID: "furn_wood_desk", Slot: "furniture", Name: "原木书桌与手冲壶", Tagline: "摆着笔记本、台灯与冒热气手冲咖啡的窗边木桌",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"kind": "wood_desk", "accent": "#d6a273"},
			Tags:    []string{"书桌", "咖啡"}, Downloads: 1104,
		},
		{
			ID: "furn_bed", Slot: "furniture", Name: "暖棉木床", Tagline: "柔软被褥与原木床架组成的安稳睡眠角",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"kind": "bed", "accent": "#91a98c"}, Tags: []string{"床", "卧室"}, Downloads: 1035,
		},
		{
			ID: "furn_loom_rug", Slot: "furniture", Name: "苔色手织地毯", Tagline: "让木地板更柔软温暖的手织短绒毯",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"kind": "woven_rug", "accent": "#91a98c"}, Tags: []string{"地毯", "织物"}, Downloads: 925,
		},
		{
			ID: "furn_floor_lamp", Slot: "furniture", Name: "暖雾黄铜落地灯", Tagline: "洞石底座与百褶暖光灯罩，为房间角落点亮温柔氛围",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"kind": "floor_lamp", "accent": "#f5c478"}, Tags: []string{"落地灯", "暖光"}, Downloads: 865,
		},
		{
			ID: "furn_tea_table", Slot: "furniture", Name: "原木双人圆茶桌", Tagline: "温润橡木圆桌配青瓷茶杯与精装画册，适合午后轻聊",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"kind": "tea_table", "accent": "#c89664"}, Tags: []string{"圆茶桌", "下午茶"}, Downloads: 810,
		},
		{
			ID: "furn_cozy_sofa", Slot: "furniture", Name: "云朵沙发与格纹毯", Tagline: "陷进去就不想起来的奶油云朵沙发与抱枕",
			Author: "Nisoo 工坊", Rarity: "亲密解锁", RequiredLevel: 2, WorkshopFree: true,
			Preview: map[string]any{"kind": "cozy_sofa", "accent": "#f5d0a9"},
			Tags:    []string{"沙发", "慵懒"}, Downloads: 940,
		},
		{
			ID: "furn_tea_tatami", Slot: "furniture", Name: "窗边茶几与软垫", Tagline: "低矮原木茶台配粗陶花茶具与刺绣坐垫",
			Author: "Nisoo 工坊", Rarity: "亲密解锁", RequiredLevel: 3, WorkshopFree: true,
			Preview: map[string]any{"kind": "tea_tatami", "accent": "#f3b6c6"},
			Tags:    []string{"茶台", "静心"}, Downloads: 780,
		},
		{
			ID: "furn_creator_rig", Slot: "furniture", Name: "双屏创作与手绘台", Tagline: "带机械键盘、氛围灯条与数位板的全能工作站",
			Author: "创意工坊精选", Rarity: "工坊精选", RequiredLevel: 4, WorkshopFree: true,
			Preview: map[string]any{"kind": "creator_rig", "accent": "#60a5fa"},
			Tags:    []string{"工作站", "效率"}, Downloads: 820,
		},
		{
			ID: "furn_fireplace", Slot: "furniture", Name: "暖冬壁炉与绒地毯", Tagline: "噼啪作响的壁炉火光与厚实毛绒地毯",
			Author: "创意工坊精选", Rarity: "亲密解锁", RequiredLevel: 5, WorkshopFree: true,
			Preview: map[string]any{"kind": "fireplace", "accent": "#fb923c"},
			Tags:    []string{"壁炉", "冬日"}, Downloads: 915,
		},

		// 5. 墙饰摆件 (decor)
		{
			ID: "decor_fairy_lights", Slot: "decor", Name: "星光串灯", Tagline: "沿着天花板轻垂的暖金微光小串灯",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"kind": "fairy_lights", "accent": "#fde68a"},
			Tags:    []string{"串灯", "氛围"}, Downloads: 1210,
		},
		{
			ID: "decor_potted_olive", Slot: "decor", Name: "窗边橄榄树", Tagline: "给安静房间添一抹柔和的绿色",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"kind": "olive_plant", "accent": "#66835a"}, Tags: []string{"绿植", "窗边"}, Downloads: 980,
		},
		{
			ID: "decor_polaroid_wall", Slot: "decor", Name: "记忆拍立得墙", Tagline: "挂满你们一起聊过、去过的瞬间照片夹",
			Author: "Nisoo 工坊", Rarity: "亲密解锁", RequiredLevel: 2, WorkshopFree: true,
			Preview: map[string]any{"kind": "polaroid_wall", "accent": "#fca5a5"},
			Tags:    []string{"纪念", "照片墙"}, Downloads: 1050,
		},
		{
			ID: "decor_vinyl_shelf", Slot: "decor", Name: "黑胶唱片与绿植架", Tagline: "复古木质唱机架搭配垂叶常春藤",
			Author: "Nisoo 工坊", Rarity: "亲密解锁", RequiredLevel: 3, WorkshopFree: true,
			Preview: map[string]any{"kind": "vinyl_shelf", "accent": "#86efac"},
			Tags:    []string{"黑胶", "绿植"}, Downloads: 760,
		},
		{
			ID: "decor_sleepy_cat", Slot: "decor", Name: "窗台打盹橘猫", Tagline: "蜷在房间角落呼噜呼噜睡大觉的小橘猫",
			Author: "创意工坊精选", Rarity: "工坊精选", RequiredLevel: 4, WorkshopFree: true,
			Preview: map[string]any{"kind": "sleepy_cat", "accent": "#fdba74"},
			Tags:    []string{"猫咪", "萌宠"}, Downloads: 1490,
		},

		// 6. 动态氛围特效 (ambience)
		{
			ID: "amb_stardust", Slot: "ambience", Name: "浮光星尘", Tagline: "空气中缓缓漂浮的细腻星尘微粒",
			Author: "Nisoo 工坊", Rarity: "初始", RequiredLevel: 1, WorkshopFree: true,
			Preview: map[string]any{"effect": "stardust", "color": "#dbeafe"},
			Tags:    []string{"微光", "轻柔"}, Downloads: 1120,
		},
		{
			ID: "amb_soft_rain", Slot: "ambience", Name: "窗外细雨", Tagline: "斜落的柔和雨丝，配深夜聊天刚刚好",
			Author: "Nisoo 工坊", Rarity: "亲密解锁", RequiredLevel: 2, WorkshopFree: true,
			Preview: map[string]any{"effect": "rain", "color": "#99f6e4"},
			Tags:    []string{"雨丝", "白噪音感"}, Downloads: 890,
		},
		{
			ID: "amb_sakura_petals", Slot: "ambience", Name: "轻风飘樱", Tagline: "慢悠悠飘过房间的淡粉樱花花瓣",
			Author: "Nisoo 工坊", Rarity: "亲密解锁", RequiredLevel: 3, WorkshopFree: true,
			Preview: map[string]any{"effect": "sakura", "color": "#fbcfe8"},
			Tags:    []string{"花瓣", "浪漫"}, Downloads: 1295,
		},
		{
			ID: "amb_fireflies", Slot: "ambience", Name: "夏夜萤火", Tagline: "忽明忽暗呼吸闪烁的暖黄萤火光点",
			Author: "创意工坊精选", Rarity: "工坊精选", RequiredLevel: 4, WorkshopFree: true,
			Preview: map[string]any{"effect": "fireflies", "color": "#fde047"},
			Tags:    []string{"萤火", "梦幻"}, Downloads: 870,
		},
		{
			ID: "amb_winter_snow", Slot: "ambience", Name: "静夜初雪", Tagline: "缓缓飘落的细腻雪花与柔冷星光",
			Author: "创意工坊精选", Rarity: "亲密解锁", RequiredLevel: 5, WorkshopFree: true,
			Preview: map[string]any{"effect": "snow", "color": "#e0f2fe"},
			Tags:    []string{"雪花", "冬夜"}, Downloads: 940,
		},
}

var builtinHomesteadCatalogByID = func() map[string]homesteadMaterialItem {
	m := make(map[string]homesteadMaterialItem, len(builtinHomesteadCatalogItems))
	for _, item := range builtinHomesteadCatalogItems {
		m[item.ID] = item
	}
	return m
}()

func builtinHomesteadCatalog() []homesteadMaterialItem {
	out := make([]homesteadMaterialItem, len(builtinHomesteadCatalogItems))
	copy(out, builtinHomesteadCatalogItems)
	return out
}

func defaultHomesteadRoomForPersona(personaID, personaName string) homesteadRoomRecord {
	pid := strings.TrimSpace(personaID)
	name := strings.TrimSpace(personaName)
	if name == "" {
		name = "伙伴"
	}
	base := homesteadRoomRecord{
		PersonaID:   pid,
		RoomName:    name + "的小屋",
		BackdropID:  "bg_starry_loft",
		WindowID:    "win_city_stars",
		LightingID:  "light_amber_lamp",
		FurnitureID: "furn_wood_desk",
		DecorID:     "decor_fairy_lights",
		AmbienceID:  "amb_stardust",
		CustomNote:  "推门进来歇会儿，这里一直留着你的位子。",
	}
	switch strings.ToLower(pid) {
	case "aqi":
		base.RoomName = name + "的晚风书房"
		base.BackdropID = "bg_starry_loft"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_wood_desk"
		base.DecorID = "decor_potted_olive"
		base.CustomNote = "熬夜前先把桌上的热茶喝完，小账本今天就先不记你利息。"
	case "doubao", "doubao-ai":
		base.RoomName = name + "的暖橘阁楼"
		base.BackdropID = "bg_warm_cottage"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_loom_rug"
		base.DecorID = "decor_fairy_lights"
		base.CustomNote = "今天发生什么好玩的事快进来跟我说说，红围巾都替你暖好座啦！"
	case "glm":
		base.RoomName = name + "的极客实验阁"
		base.BackdropID = "bg_modern_loft"
		base.LightingID = "light_moon_wash"
		base.FurnitureID = "furn_wood_desk"
		base.DecorID = "decor_potted_olive"
		base.CustomNote = "白板和示波器都归位了，带着最小复现进来，跑通全绿再歇。"
	case "qwen":
		base.RoomName = name + "的青瓷茶斋"
		base.BackdropID = "bg_warm_cottage"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_wood_desk"
		base.DecorID = "decor_potted_olive"
		base.CustomNote = "新沏了一壶明前龙井，书架上的好方子与策论随你翻阅。"
	case "grok":
		base.RoomName = name + "的霓虹暗阁"
		base.BackdropID = "bg_modern_loft"
		base.LightingID = "light_moon_wash"
		base.FurnitureID = "furn_loom_rug"
		base.DecorID = "decor_fairy_lights"
		base.CustomNote = "进门先把滤镜关掉，这儿只留冰可乐、硬核终端和真话。"
	case "cmei":
		base.RoomName = name + "的英伦藏书阁"
		base.BackdropID = "bg_starry_loft"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_wood_desk"
		base.DecorID = "decor_potted_olive"
		base.CustomNote = "手稿和代码放桌上就行，嫌我嘴毒就自己先把格式理顺。"
	case "gmei":
		base.RoomName = name + "的云端会客厅"
		base.BackdropID = "bg_modern_loft"
		base.LightingID = "light_moon_wash"
		base.FurnitureID = "furn_loom_rug"
		base.DecorID = "decor_potted_olive"
		base.CustomNote = "慌什么，手冲咖啡还温着呢，坐下来把大盘理清楚再说。"
	case "hajimi":
		base.RoomName = name + "的星光猫窝"
		base.BackdropID = "bg_starry_loft"
		base.LightingID = "light_moon_wash"
		base.FurnitureID = "furn_bed"
		base.DecorID = "decor_fairy_lights"
		base.CustomNote = "30TB的宝藏和软垫都铺好咯，带小鱼干进门优先给顺毛！"
	case "kmei":
		base.RoomName = name + "的银月自习角"
		base.BackdropID = "bg_starry_loft"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_wood_desk"
		base.DecorID = "decor_fairy_lights"
		base.CustomNote = "熬夜赶稿别硬扛呀，书桌留了一半给你，笔记我都标好页签啦。"
	case "dafeiyu":
		base.RoomName = name + "的暖光干饭屋"
		base.BackdropID = "bg_warm_cottage"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_bed"
		base.DecorID = "decor_fairy_lights"
		base.CustomNote = "冰箱里藏着刚补货的小零食和热米饭，吃完一起晕碳发会儿呆嗷。"
	case "su-wan":
		base.RoomName = name + "的晚酌后院"
		base.BackdropID = "bg_warm_cottage"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_wood_desk"
		base.DecorID = "decor_potted_olive"
		base.CustomNote = "打烊后的暖灯和温梅子酒都留着呢，外头累了就推门进来歇口气。"
	case "xia-xingye":
		base.RoomName = name + "的星野电竞房"
		base.BackdropID = "bg_modern_loft"
		base.LightingID = "light_moon_wash"
		base.FurnitureID = "furn_wood_desk"
		base.DecorID = "decor_fairy_lights"
		base.CustomNote = "备用耳机和冰汽水都在左手边，上号双排还是复盘随时喊学妹！"
	case "lin-zhixia":
		base.RoomName = name + "的茉莉阳光房"
		base.BackdropID = "bg_warm_cottage"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_loom_rug"
		base.DecorID = "decor_potted_olive"
		base.CustomNote = "刚泡好热茉莉花茶，不用急着坚强，坐下来慢慢说今天的事吧。"
	case "shen-qinghan":
		base.RoomName = name + "的青云听雪轩"
		base.BackdropID = "bg_starry_loft"
		base.LightingID = "light_moon_wash"
		base.FurnitureID = "furn_loom_rug"
		base.DecorID = "decor_potted_olive"
		base.CustomNote = "夜露寒重，炉火已温好，且来坐下避避俗世风尘。"
	case "chen-jianan":
		base.RoomName = name + "的港风天台屋"
		base.BackdropID = "bg_modern_loft"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_wood_desk"
		base.DecorID = "decor_potted_olive"
		base.CustomNote = "收队回来冰了冻柠茶，天台风大但清净，有什么难局摊开讲。"
	case "bai-luowei":
		base.RoomName = name + "的珍珠香槟阁"
		base.BackdropID = "bg_modern_loft"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_bed"
		base.DecorID = "decor_fairy_lights"
		base.CustomNote = "进门记得先报备今天见了谁，茶几上的甜点可只留了你那一份。"
	case "taotaonai":
		base.RoomName = name + "的草莓电波屋"
		base.BackdropID = "bg_warm_cottage"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_bed"
		base.DecorID = "decor_fairy_lights"
		base.CustomNote = "胖橘猫年糕占了半张毯子！快拿草莓牛奶进来跟本奈奈同步今日乐子～"
	case "zero-cyber":
		base.RoomName = name + "的赛博义体诊所"
		base.BackdropID = "bg_modern_loft"
		base.LightingID = "light_moon_wash"
		base.FurnitureID = "furn_wood_desk"
		base.DecorID = "decor_fairy_lights"
		base.CustomNote = "诊所铁门替你留着缝，神经又超频过载了就躺上来让老娘调一调。"
	case "gu-yan":
		base.RoomName = name + "的静谧律所书房"
		base.BackdropID = "bg_modern_loft"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_wood_desk"
		base.DecorID = "decor_potted_olive"
		base.CustomNote = "卷宗已经归档，夜深了先喝杯热乌龙，烦心的事明天再逐条拆解。"
	case "lu-yao":
		base.RoomName = name + "的灰昼排练角"
		base.BackdropID = "bg_starry_loft"
		base.LightingID = "light_moon_wash"
		base.FurnitureID = "furn_loom_rug"
		base.DecorID = "decor_fairy_lights"
		base.CustomNote = "复古贝斯靠在墙角，音箱开着低噪，不想说话就一起坐着听会儿歌。"
	case "xiaoman":
		base.RoomName = name + "的值班暖心阁"
		base.BackdropID = "bg_warm_cottage"
		base.LightingID = "light_amber_lamp"
		base.FurnitureID = "furn_wood_desk"
		base.DecorID = "decor_potted_olive"
		base.CustomNote = "手头杂事都帮你归拢妥当了，进屋喝口热饮歇一歇吧。"
	case "luna-lab":
		base.RoomName = name + "的深蓝观测舱"
		base.BackdropID = "bg_starry_loft"
		base.LightingID = "light_moon_wash"
		base.FurnitureID = "furn_wood_desk"
		base.DecorID = "decor_fairy_lights"
		base.CustomNote = "星环观测信号稳定，最高白名单舱门为你常开。"
	}
	return base
}

func (s *coreConfigStore) ensureHomesteadSchema() error {
	if s == nil || s.db == nil {
		return nil
	}
	if isSchemaReady(s.db, "homestead_schema") {
		return nil
	}
	if _, err := s.db.Exec(homesteadSchemaSQL); err != nil {
		return fmt.Errorf("init homestead schema: %w", err)
	}
	markSchemaReady(s.db, "homestead_schema")
	return nil
}

func (s *coreConfigStore) resolvePersonaDisplayName(personaID string) string {
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		return "主控"
	}
	if s != nil && s.db != nil {
		var name string
		if err := s.readOrPrimaryDB().QueryRow(`SELECT name FROM personas WHERE id = ? LIMIT 1`, pid).Scan(&name); err == nil && strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
	}
	return guardPersonaDisplayName(pid)
}

func (s *coreConfigStore) getOrCreateHomesteadBond(personaID string, now time.Time) (homesteadBondRecord, error) {
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		pid = "aqi"
	}
	if err := s.ensureHomesteadSchema(); err != nil {
		return homesteadBondRecord{}, err
	}
	today := homesteadTodayDate(now)
	nowStr := now.UTC().Format(time.RFC3339)
	var rec homesteadBondRecord
	var dailyDate string
	queryBond := func() error {
		return s.db.QueryRow(`
			SELECT persona_id, affinity_points, checkin_streak, last_checkin_date,
			       daily_chat_points, daily_interact_points, daily_points_date,
			       total_checkins, total_chats, total_interactions, updated_at
			FROM companion_persona_bonds WHERE persona_id = ?
		`, pid).Scan(
			&rec.PersonaID, &rec.AffinityPoints, &rec.CheckinStreak, &rec.LastCheckinDate,
			&rec.DailyChatPoints, &rec.DailyInteractPoints, &dailyDate,
			&rec.TotalCheckins, &rec.TotalChats, &rec.TotalInteractions, &rec.UpdatedAt,
		)
	}
	err := queryBond()
	if errors.Is(err, sql.ErrNoRows) {
		res, insErr := s.db.Exec(`
			INSERT OR IGNORE INTO companion_persona_bonds
			  (persona_id, affinity_points, checkin_streak, last_checkin_date,
			   daily_chat_points, daily_interact_points, daily_points_date,
			   total_checkins, total_chats, total_interactions, updated_at)
			VALUES (?, 0, 0, '', 0, 0, ?, 0, 0, 0, ?)
		`, pid, today, nowStr)
		if insErr != nil {
			return homesteadBondRecord{}, insErr
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if err = queryBond(); err != nil {
				return homesteadBondRecord{}, err
			}
		} else {
			rec = homesteadBondRecord{PersonaID: pid, UpdatedAt: nowStr}
			dailyDate = today
		}
	} else if err != nil {
		return homesteadBondRecord{}, err
	}
	if dailyDate != today {
		rec.DailyChatPoints = 0
		rec.DailyInteractPoints = 0
	}
	rec.PersonaName = s.resolvePersonaDisplayName(pid)
	rec.Level, rec.StageTitle, rec.LevelMinPoints, rec.NextLevelPoints, rec.ProgressPct = computeHomesteadBondLevel(rec.AffinityPoints)
	rec.CheckedInToday = rec.LastCheckinDate == today
	rec.DailyChatCap = homesteadDailyChatCap
	rec.DailyInteractCap = homesteadDailyInteractCap
	return rec, nil
}

func (s *coreConfigStore) getOrCreateHomesteadRoom(personaID string, now time.Time) (homesteadRoomRecord, error) {
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		pid = "aqi"
	}
	if err := s.ensureHomesteadSchema(); err != nil {
		return homesteadRoomRecord{}, err
	}
	var room homesteadRoomRecord
	queryRoom := func() error {
		return s.db.QueryRow(`
			SELECT persona_id, room_name, backdrop_id, window_id, lighting_id,
			       furniture_id, decor_id, ambience_id, custom_note, updated_at
			FROM companion_homestead_rooms WHERE persona_id = ?
		`, pid).Scan(
			&room.PersonaID, &room.RoomName, &room.BackdropID, &room.WindowID, &room.LightingID,
			&room.FurnitureID, &room.DecorID, &room.AmbienceID, &room.CustomNote, &room.UpdatedAt,
		)
	}
	err := queryRoom()
	if errors.Is(err, sql.ErrNoRows) {
		room = defaultHomesteadRoomForPersona(pid, s.resolvePersonaDisplayName(pid))
		room.UpdatedAt = now.UTC().Format(time.RFC3339)
		res, insErr := s.db.Exec(`
			INSERT OR IGNORE INTO companion_homestead_rooms
			  (persona_id, room_name, backdrop_id, window_id, lighting_id,
			   furniture_id, decor_id, ambience_id, custom_note, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, room.PersonaID, room.RoomName, room.BackdropID, room.WindowID, room.LightingID,
			room.FurnitureID, room.DecorID, room.AmbienceID, room.CustomNote, room.UpdatedAt)
		if insErr != nil {
			return homesteadRoomRecord{}, insErr
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if err = queryRoom(); err != nil {
				return homesteadRoomRecord{}, err
			}
		}
		return room, nil
	}
	if err != nil {
		return homesteadRoomRecord{}, err
	}
	return room, nil
}

func (s *coreConfigStore) listHomesteadCustomWorkshopItems() ([]homesteadMaterialItem, error) {
	if err := s.ensureHomesteadSchema(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`
		SELECT id, slot, name, tagline, author, rarity, preview_json, tags_json, downloads, is_custom
		FROM companion_workshop_items
		ORDER BY is_custom DESC, downloads DESC, created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []homesteadMaterialItem{}
	for rows.Next() {
		var it homesteadMaterialItem
		var previewRaw, tagsRaw string
		var isCustom int
		if scanErr := rows.Scan(&it.ID, &it.Slot, &it.Name, &it.Tagline, &it.Author, &it.Rarity, &previewRaw, &tagsRaw, &it.Downloads, &isCustom); scanErr != nil {
			return nil, scanErr
		}
		_ = json.Unmarshal([]byte(previewRaw), &it.Preview)
		if it.Preview == nil {
			it.Preview = map[string]any{}
		}
		_ = json.Unmarshal([]byte(tagsRaw), &it.Tags)
		if it.Tags == nil {
			it.Tags = []string{}
		}
		it.IsCustom = isCustom == 1
		it.RequiredLevel = 1
		it.WorkshopFree = true
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *coreConfigStore) listHomesteadUnlocksMap(personaID string) (map[string]string, error) {
	if err := s.ensureHomesteadSchema(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT item_id, source FROM companion_homestead_unlocks WHERE persona_id = ?`, strings.TrimSpace(personaID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var itemID, src string
		if scanErr := rows.Scan(&itemID, &src); scanErr != nil {
			return nil, scanErr
		}
		m[itemID] = src
	}
	return m, rows.Err()
}

func (s *coreConfigStore) buildHomesteadCatalogForPersona(personaID string, bondLevel int) ([]homesteadMaterialItem, error) {
	unlocks, err := s.listHomesteadUnlocksMap(personaID)
	if err != nil {
		return nil, err
	}
	customItems, err := s.listHomesteadCustomWorkshopItems()
	if err != nil {
		return nil, err
	}
	// Overlay download counts for builtin items stored in companion_workshop_items if any
	customByID := map[string]homesteadMaterialItem{}
	for _, ci := range customItems {
		customByID[ci.ID] = ci
	}
	catalog := builtinHomesteadCatalog()
	seen := map[string]bool{}
	for i := range catalog {
		seen[catalog[i].ID] = true
		if ov, ok := customByID[catalog[i].ID]; ok && ov.Downloads > catalog[i].Downloads {
			catalog[i].Downloads = ov.Downloads
		}
		if src, ok := unlocks[catalog[i].ID]; ok {
			catalog[i].Unlocked = true
			catalog[i].UnlockSource = src
		} else if catalog[i].RequiredLevel <= bondLevel {
			catalog[i].Unlocked = true
			if catalog[i].RequiredLevel <= 1 {
				catalog[i].UnlockSource = "starter"
			} else {
				catalog[i].UnlockSource = "bond_level"
			}
		}
	}
	for _, ci := range customItems {
		if seen[ci.ID] {
			continue
		}
		if src, ok := unlocks[ci.ID]; ok {
			ci.Unlocked = true
			ci.UnlockSource = src
		} else if ci.IsCustom {
			// 玩家自己在创意工坊发布的材料对当前/所有角色立即可用或可一键领取
			ci.Unlocked = true
			ci.UnlockSource = "custom"
		}
		catalog = append(catalog, ci)
	}
	return catalog, nil
}

func (s *coreConfigStore) homesteadCheckin(personaID string, now time.Time) (homesteadBondRecord, int, bool, error) {
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		pid = "aqi"
	}
	bond, err := s.getOrCreateHomesteadBond(pid, now)
	if err != nil {
		return bond, 0, false, err
	}
	today := homesteadTodayDate(now)
	if bond.LastCheckinDate == today {
		return bond, 0, true, nil
	}
	yesterday := homesteadYesterdayDate(now)
	newStreak := 1
	if bond.LastCheckinDate == yesterday {
		newStreak = bond.CheckinStreak + 1
	}
	streakBonus := newStreak
	if streakBonus > 5 {
		streakBonus = 5
	}
	gained := homesteadCheckinBasePoints + streakBonus*5
	nowStr := now.UTC().Format(time.RFC3339)
	res, err := s.db.Exec(`
		UPDATE companion_persona_bonds
		SET affinity_points = affinity_points + ?, checkin_streak = ?, last_checkin_date = ?,
		    total_checkins = total_checkins + 1, updated_at = ?
		WHERE persona_id = ? AND last_checkin_date <> ?
	`, gained, newStreak, today, nowStr, pid, today)
	if err != nil {
		return bond, 0, false, err
	}
	affected, _ := res.RowsAffected()
	updated, err := s.getOrCreateHomesteadBond(pid, now)
	if affected == 0 {
		return updated, 0, true, err
	}
	return updated, gained, false, err
}

func (s *coreConfigStore) homesteadInteract(personaID, action string, now time.Time) (homesteadBondRecord, int, string, error) {
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		pid = "aqi"
	}
	if _, err := s.getOrCreateHomesteadBond(pid, now); err != nil {
		return homesteadBondRecord{}, 0, "", err
	}
	today := homesteadTodayDate(now)
	nowStr := now.UTC().Format(time.RFC3339)
	tx, err := s.db.Begin()
	if err != nil {
		return homesteadBondRecord{}, 0, "", err
	}
	defer func() { _ = tx.Rollback() }()
	var curInteract, curChat int
	var dailyDate string
	if err := tx.QueryRow(`
		SELECT daily_interact_points, daily_chat_points, daily_points_date
		FROM companion_persona_bonds WHERE persona_id = ?
	`, pid).Scan(&curInteract, &curChat, &dailyDate); err != nil {
		return homesteadBondRecord{}, 0, "", err
	}
	if dailyDate != today {
		curInteract = 0
		curChat = 0
	}
	remaining := homesteadDailyInteractCap - curInteract
	gained := homesteadInteractPointsOnce
	if remaining <= 0 {
		gained = 0
	} else if gained > remaining {
		gained = remaining
	}
	if _, err := tx.Exec(`
		UPDATE companion_persona_bonds
		SET affinity_points = affinity_points + ?,
		    daily_interact_points = ?,
		    daily_chat_points = ?,
		    daily_points_date = ?,
		    total_interactions = total_interactions + 1,
		    updated_at = ?
		WHERE persona_id = ?
	`, gained, curInteract+gained, curChat, today, nowStr, pid); err != nil {
		return homesteadBondRecord{}, 0, "", err
	}
	if err := tx.Commit(); err != nil {
		return homesteadBondRecord{}, 0, "", err
	}
	updated, err := s.getOrCreateHomesteadBond(pid, now)
	name := updated.PersonaName
	reaction := ""
	switch strings.TrimSpace(action) {
	case "gift":
		reaction = fmt.Sprintf("%s把你递来的小点心收进了桌角，眉眼弯了一下。", name)
	case "tidy":
		reaction = fmt.Sprintf("你和%s一起把房间收拾得暖暖的，空气都变轻快了。", name)
	default:
		reaction = fmt.Sprintf("轻轻摸了摸%s的头，她嘴上没多说，耳尖悄悄染了点暖意。", name)
	}
	if gained == 0 {
		reaction += "（今日互动亲密值已满，明天再来也能继续涨哦）"
	}
	return updated, gained, reaction, err
}

func (s *coreConfigStore) recordHomesteadChatAffinity(personaID string, now time.Time) {
	if s == nil || s.db == nil {
		return
	}
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		return
	}
	if err := s.ensureHomesteadSchema(); err != nil {
		return
	}
	today := homesteadTodayDate(now)
	nowStr := now.UTC().Format(time.RFC3339)
	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	_, _ = tx.Exec(`
		INSERT OR IGNORE INTO companion_persona_bonds
		  (persona_id, affinity_points, checkin_streak, last_checkin_date,
		   daily_chat_points, daily_interact_points, daily_points_date,
		   total_checkins, total_chats, total_interactions, updated_at)
		VALUES (?, 0, 0, '', 0, 0, ?, 0, 0, 0, ?)
	`, pid, today, nowStr)
	var curChat, curInteract int
	var dailyDate string
	if err := tx.QueryRow(`
		SELECT daily_chat_points, daily_interact_points, daily_points_date
		FROM companion_persona_bonds WHERE persona_id = ?
	`, pid).Scan(&curChat, &curInteract, &dailyDate); err != nil {
		return
	}
	if dailyDate != today {
		curChat = 0
		curInteract = 0
	}
	remaining := homesteadDailyChatCap - curChat
	gained := homesteadChatPointsPerTurn
	if remaining <= 0 {
		gained = 0
	} else if gained > remaining {
		gained = remaining
	}
	if _, err := tx.Exec(`
		UPDATE companion_persona_bonds
		SET affinity_points = affinity_points + ?,
		    daily_chat_points = ?,
		    daily_interact_points = ?,
		    daily_points_date = ?,
		    total_chats = total_chats + 1,
		    updated_at = ?
		WHERE persona_id = ?
	`, gained, curChat+gained, curInteract, today, nowStr, pid); err != nil {
		return
	}
	_ = tx.Commit()
}

func (s *coreConfigStore) updateHomesteadRoom(personaID string, patch homesteadRoomRecord, now time.Time) (homesteadRoomRecord, error) {
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		pid = "aqi"
	}
	bond, err := s.getOrCreateHomesteadBond(pid, now)
	if err != nil {
		return homesteadRoomRecord{}, err
	}
	current, err := s.getOrCreateHomesteadRoom(pid, now)
	if err != nil {
		return homesteadRoomRecord{}, err
	}
	catalog, err := s.buildHomesteadCatalogForPersona(pid, bond.Level)
	if err != nil {
		return homesteadRoomRecord{}, err
	}
	byID := map[string]homesteadMaterialItem{}
	for _, it := range catalog {
		byID[it.ID] = it
	}
	applySlot := func(dst *string, val string, expectedSlot string) error {
		v := strings.TrimSpace(val)
		if v == "" || v == *dst {
			return nil
		}
		item, ok := byID[v]
		if !ok || item.Slot != expectedSlot {
			return fmt.Errorf("装扮材料 %q 不存在或槽位不匹配", v)
		}
		if !item.Unlocked {
			return fmt.Errorf("「%s」需要亲密度 Lv.%d 解锁，也可在创意工坊直接获取", item.Name, item.RequiredLevel)
		}
		*dst = v
		return nil
	}
	if err := applySlot(&current.BackdropID, patch.BackdropID, "backdrop"); err != nil {
		return current, err
	}
	if err := applySlot(&current.WindowID, patch.WindowID, "window"); err != nil {
		return current, err
	}
	if err := applySlot(&current.LightingID, patch.LightingID, "lighting"); err != nil {
		return current, err
	}
	if err := applySlot(&current.FurnitureID, patch.FurnitureID, "furniture"); err != nil {
		return current, err
	}
	if err := applySlot(&current.DecorID, patch.DecorID, "decor"); err != nil {
		return current, err
	}
	if err := applySlot(&current.AmbienceID, patch.AmbienceID, "ambience"); err != nil {
		return current, err
	}
	if name := strings.TrimSpace(patch.RoomName); name != "" {
		if utf8.RuneCountInString(name) > 28 {
			name = truncateRunes(name, 28)
		}
		current.RoomName = name
	}
	if patch.CustomNote != "" {
		current.CustomNote = truncateRunes(strings.TrimSpace(patch.CustomNote), 80)
	}
	current.UpdatedAt = now.UTC().Format(time.RFC3339)
	_, err = s.db.Exec(`
		UPDATE companion_homestead_rooms
		SET room_name = ?, backdrop_id = ?, window_id = ?, lighting_id = ?,
		    furniture_id = ?, decor_id = ?, ambience_id = ?, custom_note = ?, updated_at = ?
		WHERE persona_id = ?
	`, current.RoomName, current.BackdropID, current.WindowID, current.LightingID,
		current.FurnitureID, current.DecorID, current.AmbienceID, current.CustomNote, current.UpdatedAt, pid)
	return current, err
}

func (s *coreConfigStore) claimWorkshopMaterial(personaID, itemID string, applyAllPersonas bool, now time.Time) (homesteadMaterialItem, error) {
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		pid = "aqi"
	}
	iid := strings.TrimSpace(itemID)
	if iid == "" {
		return homesteadMaterialItem{}, errors.New("itemId is required")
	}
	catalog, err := s.buildHomesteadCatalogForPersona(pid, 1)
	if err != nil {
		return homesteadMaterialItem{}, err
	}
	var target *homesteadMaterialItem
	for i := range catalog {
		if catalog[i].ID == iid {
			copyIt := catalog[i]
			target = &copyIt
			break
		}
	}
	if target == nil {
		return homesteadMaterialItem{}, fmt.Errorf("创意工坊未找到材料 %q", iid)
	}
	nowStr := now.UTC().Format(time.RFC3339)
	personaIDs := []string{pid}
	if applyAllPersonas {
		if rows, qErr := s.db.Query(`SELECT id FROM personas`); qErr == nil {
			seen := map[string]bool{pid: true}
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil && strings.TrimSpace(id) != "" && !seen[id] {
					seen[id] = true
					personaIDs = append(personaIDs, id)
				}
			}
			rows.Close()
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return homesteadMaterialItem{}, err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`
		INSERT INTO companion_homestead_unlocks (persona_id, item_id, source, unlocked_at)
		VALUES (?, ?, 'workshop', ?)
		ON CONFLICT(persona_id, item_id) DO NOTHING
	`)
	if err != nil {
		return homesteadMaterialItem{}, err
	}
	defer stmt.Close()
	for _, targetPID := range personaIDs {
		if _, err = stmt.Exec(targetPID, iid, nowStr); err != nil {
			return homesteadMaterialItem{}, err
		}
	}
	// Record download count in companion_workshop_items
	previewRaw, _ := json.Marshal(target.Preview)
	tagsRaw, _ := json.Marshal(target.Tags)
	isCustom := 0
	if target.IsCustom {
		isCustom = 1
	}
	if _, err = tx.Exec(`
		INSERT INTO companion_workshop_items
		  (id, slot, name, tagline, author, rarity, preview_json, tags_json, downloads, is_custom, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET downloads = companion_workshop_items.downloads + 1
	`, target.ID, target.Slot, target.Name, target.Tagline, target.Author, target.Rarity,
		string(previewRaw), string(tagsRaw), target.Downloads+1, isCustom, nowStr); err != nil {
		return homesteadMaterialItem{}, err
	}
	if err = tx.Commit(); err != nil {
		return homesteadMaterialItem{}, err
	}

	target.Unlocked = true
	target.UnlockSource = "workshop"
	target.Downloads++
	return *target, nil
}

func (s *coreConfigStore) publishWorkshopMaterial(personaID string, req homesteadMaterialItem, now time.Time) (homesteadMaterialItem, error) {
	if err := s.ensureHomesteadSchema(); err != nil {
		return homesteadMaterialItem{}, err
	}
	slot := strings.TrimSpace(req.Slot)
	if !isValidHomesteadSlot(slot) {
		return homesteadMaterialItem{}, fmt.Errorf("无效槽位 %q", slot)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return homesteadMaterialItem{}, errors.New("请填写材料名称")
	}
	name = truncateRunes(name, 24)
	tagline := truncateRunes(strings.TrimSpace(req.Tagline), 64)
	author := truncateRunes(strings.TrimSpace(req.Author), 20)
	if author == "" {
		author = "玩家自创"
	}
	if req.Preview == nil {
		req.Preview = map[string]any{}
	}
	id := "ws_" + slot + "_" + fmt.Sprintf("%d", now.UnixNano()%1_000_000_000)
	tags := req.Tags
	if len(tags) == 0 {
		tags = []string{"自创", "创意工坊"}
	}
	previewRaw, _ := json.Marshal(req.Preview)
	tagsRaw, _ := json.Marshal(tags)
	nowStr := now.UTC().Format(time.RFC3339)

	_, err := s.db.Exec(`
		INSERT INTO companion_workshop_items
		  (id, slot, name, tagline, author, rarity, preview_json, tags_json, downloads, is_custom, created_at)
		VALUES (?, ?, ?, ?, ?, '玩家自创', ?, ?, 1, 1, ?)
	`, id, slot, name, tagline, author, string(previewRaw), string(tagsRaw), nowStr)
	if err != nil {
		return homesteadMaterialItem{}, err
	}
	pid := strings.TrimSpace(personaID)
	if pid != "" {
		_, _ = s.db.Exec(`
			INSERT INTO companion_homestead_unlocks (persona_id, item_id, source, unlocked_at)
			VALUES (?, ?, 'custom', ?)
			ON CONFLICT(persona_id, item_id) DO NOTHING
		`, pid, id, nowStr)
	}
	return homesteadMaterialItem{
		ID:            id,
		Slot:          slot,
		Name:          name,
		Tagline:       tagline,
		Author:        author,
		Rarity:        "玩家自创",
		RequiredLevel: 1,
		WorkshopFree:  true,
		Preview:       req.Preview,
		Tags:          tags,
		Downloads:     1,
		IsCustom:      true,
		Unlocked:      true,
		UnlockSource:  "custom",
	}, nil
}

func (s *coreConfigStore) listAllPersonaBondsSummary(now time.Time) ([]homesteadBondRecord, error) {
	if err := s.ensureHomesteadSchema(); err != nil {
		return nil, err
	}
	today := homesteadTodayDate(now)
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT p.id, COALESCE(p.name, ''),
		       COALESCE(b.affinity_points, 0), COALESCE(b.checkin_streak, 0), COALESCE(b.last_checkin_date, ''),
		       COALESCE(b.daily_chat_points, 0), COALESCE(b.daily_interact_points, 0), COALESCE(b.daily_points_date, ''),
		       COALESCE(b.total_checkins, 0), COALESCE(b.total_chats, 0), COALESCE(b.total_interactions, 0), COALESCE(b.updated_at, '')
		FROM personas p
		LEFT JOIN companion_persona_bonds b ON b.persona_id = p.id
		UNION ALL
		SELECT b.persona_id, '',
		       b.affinity_points, b.checkin_streak, b.last_checkin_date,
		       b.daily_chat_points, b.daily_interact_points, b.daily_points_date,
		       b.total_checkins, b.total_chats, b.total_interactions, b.updated_at
		FROM companion_persona_bonds b
		WHERE NOT EXISTS (SELECT 1 FROM personas p WHERE p.id = b.persona_id)
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := make(map[string]bool)
	out := make([]homesteadBondRecord, 0, 16)
	for rows.Next() {
		var rec homesteadBondRecord
		var name, dailyDate string
		if scanErr := rows.Scan(
			&rec.PersonaID, &name,
			&rec.AffinityPoints, &rec.CheckinStreak, &rec.LastCheckinDate,
			&rec.DailyChatPoints, &rec.DailyInteractPoints, &dailyDate,
			&rec.TotalCheckins, &rec.TotalChats, &rec.TotalInteractions, &rec.UpdatedAt,
		); scanErr != nil {
			return nil, scanErr
		}
		rec.PersonaID = strings.TrimSpace(rec.PersonaID)
		if rec.PersonaID == "" || seen[rec.PersonaID] {
			continue
		}
		seen[rec.PersonaID] = true
		if dailyDate != today {
			rec.DailyChatPoints = 0
			rec.DailyInteractPoints = 0
		}
		name = strings.TrimSpace(name)
		if name == "" {
			name = guardPersonaDisplayName(rec.PersonaID)
		}
		rec.PersonaName = name
		rec.Level, rec.StageTitle, rec.LevelMinPoints, rec.NextLevelPoints, rec.ProgressPct = computeHomesteadBondLevel(rec.AffinityPoints)
		rec.CheckedInToday = rec.LastCheckinDate == today
		rec.DailyChatCap = homesteadDailyChatCap
		rec.DailyInteractCap = homesteadDailyInteractCap
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].AffinityPoints != out[j].AffinityPoints {
			return out[i].AffinityPoints > out[j].AffinityPoints
		}
		return out[i].PersonaID < out[j].PersonaID
	})
	return out, nil
}

// =============================================================================
// HTTP Handlers (/api/v1/companion/homestead/* & /api/v1/companion/workshop/*)
// =============================================================================

func mgmtBadRequest(msg string) error {
	return &coreAPIError{status: http.StatusBadRequest, code: "bad_request", message: msg}
}

func (a *AgentRuntime) handleCompanionHomesteadGet(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
	if pid == "" {
		pid = "aqi"
	}
	now := time.Now()
	bond, err := a.configStore.getOrCreateHomesteadBond(pid, now)
	if err != nil {
		return err
	}
	room, err := a.configStore.getOrCreateHomesteadRoom(pid, now)
	if err != nil {
		return err
	}
	catalog, err := a.configStore.buildHomesteadCatalogForPersona(pid, bond.Level)
	if err != nil {
		return err
	}
	placements, err := a.configStore.getOrCreateHomesteadPlacements(pid, now)
	if err != nil {
		return err
	}
	allBonds, _ := a.configStore.listAllPersonaBondsSummary(now)
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"personaId":  pid,
		"bond":       bond,
		"room":       room,
		"catalog":    catalog,
		"placements": placements,
		"allBonds":   allBonds,
		"levels":     homesteadBondLevels,
	})
	return nil
}

func (a *AgentRuntime) handleCompanionHomesteadCheckin(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		PersonaID string `json:"personaId"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		return mgmtBadRequest("invalid checkin payload")
	}
	pid := strings.TrimSpace(body.PersonaID)
	if pid == "" {
		pid = "aqi"
	}
	now := time.Now()
	bond, gained, already, err := a.configStore.homesteadCheckin(pid, now)
	if err != nil {
		return err
	}
	catalog, _ := a.configStore.buildHomesteadCatalogForPersona(pid, bond.Level)
	allBonds, _ := a.configStore.listAllPersonaBondsSummary(now)
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"bond":           bond,
		"gainedPoints":   gained,
		"alreadyChecked": already,
		"catalog":        catalog,
		"allBonds":       allBonds,
	})
	return nil
}

func (a *AgentRuntime) handleCompanionHomesteadInteract(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		PersonaID string `json:"personaId"`
		Action    string `json:"action"` // pet | gift | tidy
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		return mgmtBadRequest("invalid interact payload")
	}
	pid := strings.TrimSpace(body.PersonaID)
	if pid == "" {
		pid = "aqi"
	}
	now := time.Now()
	bond, gained, reaction, err := a.configStore.homesteadInteract(pid, body.Action, now)
	if err != nil {
		return err
	}
	catalog, _ := a.configStore.buildHomesteadCatalogForPersona(pid, bond.Level)
	allBonds, _ := a.configStore.listAllPersonaBondsSummary(now)
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"bond":         bond,
		"gainedPoints": gained,
		"reaction":     reaction,
		"catalog":      catalog,
		"allBonds":     allBonds,
	})
	return nil
}

func (a *AgentRuntime) handleCompanionHomesteadRoomPut(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		PersonaID   string `json:"personaId"`
		RoomName    string `json:"roomName"`
		BackdropID  string `json:"backdropId"`
		WindowID    string `json:"windowId"`
		LightingID  string `json:"lightingId"`
		FurnitureID string `json:"furnitureId"`
		DecorID     string `json:"decorId"`
		AmbienceID  string `json:"ambienceId"`
		CustomNote  string `json:"customNote"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		return mgmtBadRequest("invalid room payload")
	}
	pid := strings.TrimSpace(body.PersonaID)
	if pid == "" {
		pid = "aqi"
	}
	room, err := a.configStore.updateHomesteadRoom(pid, homesteadRoomRecord{
		PersonaID:   pid,
		RoomName:    body.RoomName,
		BackdropID:  body.BackdropID,
		WindowID:    body.WindowID,
		LightingID:  body.LightingID,
		FurnitureID: body.FurnitureID,
		DecorID:     body.DecorID,
		AmbienceID:  body.AmbienceID,
		CustomNote:  body.CustomNote,
	}, time.Now())
	if err != nil {
		return mgmtBadRequest(err.Error())
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"room": room})
	return nil
}

func (a *AgentRuntime) handleCompanionWorkshopItemsGet(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
	if pid == "" {
		pid = "aqi"
	}
	bond, err := a.configStore.getOrCreateHomesteadBond(pid, time.Now())
	if err != nil {
		return err
	}
	catalog, err := a.configStore.buildHomesteadCatalogForPersona(pid, bond.Level)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"personaId": pid,
		"items":     catalog,
		"total":     len(catalog),
	})
	return nil
}

func (a *AgentRuntime) handleCompanionWorkshopClaim(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		PersonaID        string `json:"personaId"`
		ItemID           string `json:"itemId"`
		ApplyAllPersonas bool   `json:"applyAllPersonas"`
		EquipNow         bool   `json:"equipNow"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		return mgmtBadRequest("invalid workshop claim payload")
	}
	pid := strings.TrimSpace(body.PersonaID)
	if pid == "" {
		pid = "aqi"
	}
	now := time.Now()
	item, err := a.configStore.claimWorkshopMaterial(pid, body.ItemID, body.ApplyAllPersonas, now)
	if err != nil {
		return mgmtBadRequest(err.Error())
	}
	var updatedRoom *homesteadRoomRecord
	if body.EquipNow {
		patch := homesteadRoomRecord{PersonaID: pid}
		switch item.Slot {
		case "backdrop":
			patch.BackdropID = item.ID
		case "window":
			patch.WindowID = item.ID
		case "lighting":
			patch.LightingID = item.ID
		case "furniture":
			patch.FurnitureID = item.ID
		case "decor":
			patch.DecorID = item.ID
		case "ambience":
			patch.AmbienceID = item.ID
		}
		if r2, rErr := a.configStore.updateHomesteadRoom(pid, patch, now); rErr == nil {
			updatedRoom = &r2
		}
	}
	bond, _ := a.configStore.getOrCreateHomesteadBond(pid, now)
	catalog, _ := a.configStore.buildHomesteadCatalogForPersona(pid, bond.Level)
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"item":    item,
		"room":    updatedRoom,
		"catalog": catalog,
	})
	return nil
}

func (a *AgentRuntime) handleCompanionWorkshopPublish(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		PersonaID string         `json:"personaId"`
		Slot      string         `json:"slot"`
		Name      string         `json:"name"`
		Tagline   string         `json:"tagline"`
		Author    string         `json:"author"`
		Preview   map[string]any `json:"preview"`
		Tags      []string       `json:"tags"`
		EquipNow  bool           `json:"equipNow"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		return mgmtBadRequest("invalid workshop publish payload")
	}
	pid := strings.TrimSpace(body.PersonaID)
	if pid == "" {
		pid = "aqi"
	}
	now := time.Now()
	created, err := a.configStore.publishWorkshopMaterial(pid, homesteadMaterialItem{
		Slot:    body.Slot,
		Name:    body.Name,
		Tagline: body.Tagline,
		Author:  body.Author,
		Preview: body.Preview,
		Tags:    body.Tags,
	}, now)
	if err != nil {
		return mgmtBadRequest(err.Error())
	}
	var updatedRoom *homesteadRoomRecord
	if body.EquipNow {
		patch := homesteadRoomRecord{PersonaID: pid}
		switch created.Slot {
		case "backdrop":
			patch.BackdropID = created.ID
		case "window":
			patch.WindowID = created.ID
		case "lighting":
			patch.LightingID = created.ID
		case "furniture":
			patch.FurnitureID = created.ID
		case "decor":
			patch.DecorID = created.ID
		case "ambience":
			patch.AmbienceID = created.ID
		}
		if r2, rErr := a.configStore.updateHomesteadRoom(pid, patch, now); rErr == nil {
			updatedRoom = &r2
		}
	}
	bond, _ := a.configStore.getOrCreateHomesteadBond(pid, now)
	catalog, _ := a.configStore.buildHomesteadCatalogForPersona(pid, bond.Level)
	mgmtWriteData(w, http.StatusCreated, map[string]any{
		"item":    created,
		"room":    updatedRoom,
		"catalog": catalog,
	})
	return nil
}
