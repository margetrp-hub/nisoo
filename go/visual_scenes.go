package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type visualSceneRecord struct {
	ID           string   `json:"id"`
	Namespace    string   `json:"namespace"`
	Name         string   `json:"name"`
	Category     string   `json:"category"` // solo | ensemble | both
	ScenePrompt  string   `json:"scenePrompt"`
	LightingHint string   `json:"lightingHint"`
	ActionHint   string   `json:"actionHint"`
	CameraHint   string   `json:"cameraHint"`
	MoodHint     string   `json:"moodHint"`
	Tags         []string `json:"tags"`
	PersonaIDs   []string `json:"personaIds"`
	Enabled      bool     `json:"enabled"`
	Priority     int      `json:"priority"`
	CreatedAt    string   `json:"createdAt"`
	UpdatedAt    string   `json:"updatedAt"`
}

type visualScenePayload struct {
	ID           *string   `json:"id"`
	Name         *string   `json:"name"`
	Category     *string   `json:"category"`
	ScenePrompt  *string   `json:"scenePrompt"`
	LightingHint *string   `json:"lightingHint"`
	ActionHint   *string   `json:"actionHint"`
	CameraHint   *string   `json:"cameraHint"`
	MoodHint     *string   `json:"moodHint"`
	Tags         *[]string `json:"tags"`
	PersonaIDs   *[]string `json:"personaIds"`
	Enabled      *bool     `json:"enabled"`
	Priority     *int      `json:"priority"`
}

var coreVisualSceneCreateFields = coreFieldSet(
	"id", "name", "category", "scenePrompt", "lightingHint", "actionHint",
	"cameraHint", "moodHint", "tags", "personaIds", "enabled", "priority",
)

var coreVisualSceneUpdateFields = coreFieldSet(
	"name", "category", "scenePrompt", "lightingHint", "actionHint",
	"cameraHint", "moodHint", "tags", "personaIds", "enabled", "priority",
)

const visualScenesSeedMarkerKey = "visual_scenes_seeded_v1"

func normalizeVisualSceneCategory(raw string) (string, error) {
	c := strings.ToLower(strings.TrimSpace(raw))
	if c == "" {
		return "both", nil
	}
	switch c {
	case "solo", "ensemble", "both":
		return c, nil
	default:
		return "", coreInvalid("category must be solo, ensemble, or both")
	}
}

func scanVisualScene(scanner interface{ Scan(...any) error }) (visualSceneRecord, error) {
	var rec visualSceneRecord
	var tagsJSON, personaIDsJSON string
	var enabledInt int
	err := scanner.Scan(
		&rec.ID, &rec.Namespace, &rec.Name, &rec.Category,
		&rec.ScenePrompt, &rec.LightingHint, &rec.ActionHint, &rec.CameraHint, &rec.MoodHint,
		&tagsJSON, &personaIDsJSON, &enabledInt, &rec.Priority, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if err != nil {
		return rec, err
	}
	rec.Enabled = enabledInt != 0
	rec.Tags = []string{}
	rec.PersonaIDs = []string{}
	_ = json.Unmarshal([]byte(tagsJSON), &rec.Tags)
	_ = json.Unmarshal([]byte(personaIDsJSON), &rec.PersonaIDs)
	if rec.Tags == nil {
		rec.Tags = []string{}
	}
	if rec.PersonaIDs == nil {
		rec.PersonaIDs = []string{}
	}
	return rec, nil
}

func (s *coreConfigStore) listVisualScenes(namespace string) ([]visualSceneRecord, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return nil, err
	}
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT id, namespace, name, category, scene_prompt, lighting_hint, action_hint, camera_hint, mood_hint,
		       tags_json, persona_ids_json, enabled, priority, created_at, updated_at
		FROM visual_scenes
		WHERE namespace = ?
		ORDER BY priority DESC, updated_at DESC, id
	`, ns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []visualSceneRecord{}
	for rows.Next() {
		item, scanErr := scanVisualScene(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *coreConfigStore) listActiveVisualScenes(namespace, personaID string, isEnsemble bool) ([]visualSceneRecord, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return nil, err
	}
	excludedCategory := "ensemble"
	if isEnsemble {
		excludedCategory = "solo"
	}
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT id, namespace, name, category, scene_prompt, lighting_hint, action_hint, camera_hint, mood_hint,
		       tags_json, persona_ids_json, enabled, priority, created_at, updated_at
		FROM visual_scenes
		WHERE namespace = ? AND enabled = 1 AND category <> ?
		ORDER BY priority DESC, updated_at DESC, id
	`, ns, excludedCategory)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pid := strings.ToLower(strings.TrimSpace(personaID))
	filtered := make([]visualSceneRecord, 0, 16)
	for rows.Next() {
		sc, scanErr := scanVisualScene(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		if len(sc.PersonaIDs) > 0 && pid != "" {
			matched := false
			for _, target := range sc.PersonaIDs {
				if strings.EqualFold(strings.TrimSpace(target), pid) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		filtered = append(filtered, sc)
	}
	return filtered, rows.Err()
}

func (s *coreConfigStore) visualSceneByID(namespace, id string) (visualSceneRecord, bool, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return visualSceneRecord{}, false, err
	}
	item, err := scanVisualScene(s.readOrPrimaryDB().QueryRow(`
		SELECT id, namespace, name, category, scene_prompt, lighting_hint, action_hint, camera_hint, mood_hint,
		       tags_json, persona_ids_json, enabled, priority, created_at, updated_at
		FROM visual_scenes
		WHERE namespace = ? AND id = ?
	`, ns, id))
	if errors.Is(err, sql.ErrNoRows) {
		return visualSceneRecord{}, false, nil
	}
	return item, err == nil, err
}

func visualSceneValues(payload visualScenePayload, current visualSceneRecord) (visualSceneRecord, error) {
	var err error
	if payload.Name != nil {
		current.Name = strings.TrimSpace(*payload.Name)
	}
	if current.Name == "" {
		return current, coreInvalid("scene name is required")
	}
	if payload.Category != nil {
		current.Category, err = normalizeVisualSceneCategory(*payload.Category)
		if err != nil {
			return current, err
		}
	} else if current.Category == "" {
		current.Category = "both"
	}
	if payload.ScenePrompt != nil {
		current.ScenePrompt = strings.TrimSpace(*payload.ScenePrompt)
	}
	if current.ScenePrompt == "" {
		return current, coreInvalid("scenePrompt is required")
	}
	if payload.LightingHint != nil {
		current.LightingHint = strings.TrimSpace(*payload.LightingHint)
	}
	if payload.ActionHint != nil {
		current.ActionHint = strings.TrimSpace(*payload.ActionHint)
	}
	if payload.CameraHint != nil {
		current.CameraHint = strings.TrimSpace(*payload.CameraHint)
	}
	if payload.MoodHint != nil {
		current.MoodHint = strings.TrimSpace(*payload.MoodHint)
	}
	current.Tags, err = coreStringListValue(payload.Tags, current.Tags, "tags", 24, 60)
	if err != nil {
		return current, err
	}
	current.PersonaIDs, err = coreStringListValue(payload.PersonaIDs, current.PersonaIDs, "personaIds", 64, 120)
	if err != nil {
		return current, err
	}
	if payload.Enabled != nil {
		current.Enabled = *payload.Enabled
	}
	if payload.Priority != nil {
		current.Priority = *payload.Priority
	}
	return current, nil
}

func (s *coreConfigStore) createVisualScene(namespace string, payload visualScenePayload) (visualSceneRecord, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return visualSceneRecord{}, err
	}
	id := ""
	if payload.ID != nil {
		id = strings.TrimSpace(*payload.ID)
	}
	if id == "" {
		var idErr error
		id, idErr = randomID("scene")
		if idErr != nil {
			return visualSceneRecord{}, idErr
		}
	}
	if _, found, err := s.visualSceneByID(ns, id); err != nil {
		return visualSceneRecord{}, err
	} else if found {
		return visualSceneRecord{}, &coreAPIError{status: http.StatusConflict, code: "conflict", message: "visual scene id already exists"}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	item, err := visualSceneValues(payload, visualSceneRecord{
		ID:        id,
		Namespace: ns,
		Category:  "both",
		Tags:      []string{},
		PersonaIDs: []string{},
		Enabled:   true,
		Priority:  50,
		CreatedAt: now,
		UpdatedAt: now,
	})
	if err != nil {
		return visualSceneRecord{}, err
	}
	tagsJSON, _ := json.Marshal(item.Tags)
	personaIDsJSON, _ := json.Marshal(item.PersonaIDs)
	enabledInt := 0
	if item.Enabled {
		enabledInt = 1
	}
	_, err = s.db.Exec(`
		INSERT INTO visual_scenes (
			id, namespace, name, category, scene_prompt, lighting_hint, action_hint, camera_hint, mood_hint,
			tags_json, persona_ids_json, enabled, priority, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, item.ID, item.Namespace, item.Name, item.Category, item.ScenePrompt, item.LightingHint,
		item.ActionHint, item.CameraHint, item.MoodHint, string(tagsJSON), string(personaIDsJSON),
		enabledInt, item.Priority, item.CreatedAt, item.UpdatedAt)
	if err != nil {
		return visualSceneRecord{}, err
	}
	return item, nil
}

func (s *coreConfigStore) updateVisualScene(namespace, id string, payload visualScenePayload) (visualSceneRecord, bool, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return visualSceneRecord{}, false, err
	}
	current, found, err := s.visualSceneByID(ns, id)
	if err != nil || !found {
		return visualSceneRecord{}, found, err
	}
	current.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	updated, err := visualSceneValues(payload, current)
	if err != nil {
		return visualSceneRecord{}, true, err
	}
	tagsJSON, _ := json.Marshal(updated.Tags)
	personaIDsJSON, _ := json.Marshal(updated.PersonaIDs)
	enabledInt := 0
	if updated.Enabled {
		enabledInt = 1
	}
	_, err = s.db.Exec(`
		UPDATE visual_scenes SET
			name = ?, category = ?, scene_prompt = ?, lighting_hint = ?, action_hint = ?,
			camera_hint = ?, mood_hint = ?, tags_json = ?, persona_ids_json = ?,
			enabled = ?, priority = ?, updated_at = ?
		WHERE namespace = ? AND id = ?
	`, updated.Name, updated.Category, updated.ScenePrompt, updated.LightingHint, updated.ActionHint,
		updated.CameraHint, updated.MoodHint, string(tagsJSON), string(personaIDsJSON),
		enabledInt, updated.Priority, updated.UpdatedAt, ns, id)
	return updated, err == nil, err
}

func (s *coreConfigStore) deleteVisualScene(namespace, id string) (bool, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return false, err
	}
	res, err := s.db.Exec(`DELETE FROM visual_scenes WHERE namespace = ? AND id = ?`, ns, id)
	if err != nil {
		return false, err
	}
	affected, _ := res.RowsAffected()
	return affected > 0, nil
}

func (s *coreConfigStore) handleVisualSceneRequest(w http.ResponseWriter, r *http.Request, path string) error {
	namespace, err := normalizeCoreNamespace(r.URL.Query().Get("namespace"))
	if err != nil {
		return err
	}
	if path == "/api/v1/visual-scenes" {
		switch r.Method {
		case http.MethodGet:
			items, err := s.listVisualScenes(namespace)
			if err != nil {
				return err
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"items": items, "total": len(items)}})
			return nil
		case http.MethodPost:
			var payload visualScenePayload
			if _, err := decodeCoreObject(r, coreVisualSceneCreateFields, "visual scene", &payload); err != nil {
				return err
			}
			created, err := s.createVisualScene(namespace, payload)
			if err != nil {
				return err
			}
			writeJSON(w, http.StatusCreated, map[string]any{"data": created})
			return nil
		default:
			return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
		}
	}
	id, err := parseCorePathID(strings.TrimPrefix(path, "/api/v1/visual-scenes/"))
	if err != nil {
		return err
	}
	switch r.Method {
	case http.MethodGet:
		item, found, err := s.visualSceneByID(namespace, id)
		if err != nil {
			return err
		}
		if !found {
			return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "visual scene not found"}
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": item})
	case http.MethodPut:
		var payload visualScenePayload
		if _, err := decodeCoreObject(r, coreVisualSceneUpdateFields, "visual scene", &payload); err != nil {
			return err
		}
		updated, found, err := s.updateVisualScene(namespace, id, payload)
		if err != nil {
			return err
		}
		if !found {
			return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "visual scene not found"}
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": updated})
	case http.MethodDelete:
		deleted, err := s.deleteVisualScene(namespace, id)
		if err != nil {
			return err
		}
		if !deleted {
			return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "visual scene not found"}
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"id": id, "deleted": true}})
	default:
		return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
	}
	return nil
}

func visualSceneMatchesTimeOfDay(sc visualSceneRecord, hour int) bool {
	combined := sc.Name + " " + sc.ScenePrompt + " " + sc.LightingHint + " " + strings.Join(sc.Tags, " ")
	isDaytime := hour >= 7 && hour < 17
	isLateNight := hour >= 21 || hour < 6
	if isDaytime {
		for _, nightCue := range []string{"夜景", "夏夜", "雨夜", "霓虹", "夜市", "灯串", "星空", "夜晚", "晚霞", "黄昏", "落日", "日落", "暮色", "天幕"} {
			if strings.Contains(combined, nightCue) {
				return false
			}
		}
	}
	if isLateNight {
		for _, dayCue := range []string{"晴空", "阳光", "午后", "午间", "晨间", "日光", "碎金海面", "树影", "碧海蓝天"} {
			if strings.Contains(combined, dayCue) {
				return false
			}
		}
	}
	return true
}

func (s *coreConfigStore) pickIndependentVisualScene(personaID string, isEnsemble bool, seed uint64, history []visualGenerationPlan) (visualSceneRecord, bool) {
	return s.pickIndependentVisualSceneAt(personaID, isEnsemble, seed, history, time.Now())
}

func (s *coreConfigStore) pickIndependentVisualSceneAt(personaID string, isEnsemble bool, seed uint64, history []visualGenerationPlan, now time.Time) (visualSceneRecord, bool) {
	if s == nil || s.db == nil {
		return visualSceneRecord{}, false
	}
	scenes, err := s.listActiveVisualScenes("default", personaID, isEnsemble)
	if err != nil || len(scenes) == 0 {
		return visualSceneRecord{}, false
	}
	local := now.In(visualDirectorLocation("Asia/Shanghai"))
	timeFiltered := make([]visualSceneRecord, 0, len(scenes))
	for _, sc := range scenes {
		if visualSceneMatchesTimeOfDay(sc, local.Hour()) {
			timeFiltered = append(timeFiltered, sc)
		}
	}
	if len(timeFiltered) > 0 {
		scenes = timeFiltered
	}
	used := map[string]bool{}
	limit := min(4, len(history))
	for i := 0; i < limit; i++ {
		if prev := strings.TrimSpace(history[i].Variables["scene"]); prev != "" {
			used[prev] = true
		}
	}
	candidates := make([]visualSceneRecord, 0, len(scenes))
	for _, sc := range scenes {
		if !used[sc.ScenePrompt] {
			candidates = append(candidates, sc)
		}
	}
	if len(candidates) == 0 {
		candidates = scenes
	}
	idx := int(seed % uint64(len(candidates)))
	return candidates[idx], true
}

func seedDefaultVisualScenes(tx coreSchemaTx, nowValue string) error {
	res, err := tx.Exec(
		`INSERT OR IGNORE INTO integration_settings (id, config_json, updated_at) VALUES (?, ?, ?)`,
		visualScenesSeedMarkerKey, fmt.Sprintf(`{"seededAt":%q,"count":16}`, nowValue), nowValue,
	)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return nil
	}

	type sceneSeed struct {
		id, name, category, scenePrompt, light, action, camera, mood string
		tags                                                         []string
		priority                                                     int
	}
	seeds := []sceneSeed{
		{
			"scene-shibuya-overpass-dusk", "涩谷天桥蓝调黄昏", "both",
			"东京都市天桥透明玻璃栏杆旁，远景是夕阳落日与刚亮起的城市霓虹车流轨迹",
			"日落余晖冷暖撞色霓虹光，发丝边缘透出暖金与淡紫冷调轮廓光",
			"凭栏吹风回眸或自然转身，表情轻松灵动",
			"中近景平视错位构图，保留都市纵深城市虚化", "松弛鲜活",
			[]string{"都市", "黄昏", "日系街头"}, 95,
		},
		{
			"scene-kamogawa-night-deck", "京都鸭川夏夜川床", "both",
			"木质临水纳凉露台与微风轻拂的河岸石阶，远处灯笼与水面倒影泛着暖意",
			"温暖微黄和风灯笼氛围光与清澈夜景肤色补光",
			"斜倚木栏乘凉聊天，手托下巴或自然看向镜头",
			"中景环境人像，保留灯影水流立体背景", "惬意自在",
			[]string{"夜景", "夏夜", "微风"}, 92,
		},
		{
			"scene-kamakura-seaside-rail", "镰仓海岸晴空海风", "both",
			"碧海蓝天映衬下的沿海公路栏杆与阳光斑驳人行坡道，远处闪烁碎金海面",
			"清透午后自然晴光与海面漫反射柔光",
			"海风拂发随性驻足，手轻拢鬓角自然浅笑",
			"平视半身或九分身街拍构图，海平线舒展透亮", "明朗治愈",
			[]string{"海边", "晴天", "户外"}, 94,
		},
		{
			"scene-sunlit-glasshouse-cafe", "日光玻璃温室咖啡馆", "both",
			"挑高采光良好的玻璃花房咖啡馆，环绕龟背竹、白纱帘与原木吧台细节",
			"穿透玻璃天顶的通透漫射日光与绿植清影",
			"倚在木桌边放下冰饮抬头看过来，神态鲜活自然",
			"柔和略俯角生活抓拍，不过度居中摆拍", "清新慵懒",
			[]string{"咖啡馆", "日光", "绿植"}, 90,
		},
		{
			"scene-modern-art-gallery", "现代美术馆极简光影厅", "solo",
			"极简清水混凝土美术馆长廊，一侧大面积落影几何窗框投下干净斜影",
			"高对比干净建筑自然斜阳与柔白墙面漫反射",
			"看展时微侧身步态停顿，目光清澈回望",
			"微仰或平视中近景建筑几何构图，高级电影质感", "矜贵高级",
			[]string{"美术馆", "建筑", "极简"}, 91,
		},
		{
			"scene-vintage-two-story-library", "复古木质二层图书馆", "solo",
			"温润深胡桃木书架与二楼雕花铁艺回廊，桌面暖绿台灯与摊开的精装书页",
			"窗侧午后斜光配合台灯暖光，凸显干净五官立体感",
			"指尖停在书脊旁微微回头看过来",
			"中近景纵深廊道视角，人物居左或居右错落", "知性沉静",
			[]string{"书店", "图书馆", "复古"}, 88,
		},
		{
			"scene-rooftop-sunset-orange", "高空露台落日橘海", "both",
			"高层建筑全景露天观景露台，天边层层铺开橘粉晚霞与微亮的城市天际线",
			"黄金时刻橘粉逆光，皮肤通透柔亮、发丝发光",
			"迎晚风舒展站姿或倚栏回头笑聊",
			"中景或广角全景构图，带开阔天际线", "浪漫开阔",
			[]string{"天台", "落日", "城市全景"}, 96,
		},
		{
			"scene-rainy-neon-alley", "微雨后霓虹石板小巷", "both",
			"雨歇后微湿反光的城市时尚街巷，两侧精品橱窗与暖粉青蓝霓虹灯牌散景",
			"夜间湿润路面炫彩倒影补光与通透立体打光",
			"逛街途中突然回头招呼，带鲜活互动感",
			"街头对角线平视抓拍，景深自然虚化", "氛围潮酷",
			[]string{"雨夜", "霓虹", "街拍"}, 89,
		},
		{
			"scene-autumn-ginkgo-avenue", "秋日银杏大道长椅", "both",
			"落满金黄银杏叶的林荫慢行道与铸铁长椅，午后阳光穿过枝叶洒下碎金光斑",
			"暖阳散射穿透树冠光斑，发丝透亮柔润",
			"步履轻快踩过落叶或坐在长椅上微偏头微笑",
			"自然街拍中景视角，前景保留一抹虚化秋叶", "温暖文艺",
			[]string{"秋日", "银杏", "街头"}, 87,
		},
		{
			"scene-lighthouse-boardwalk", "海边灯塔木栈道", "both",
			"延伸向蓝色海湾的栈桥木步道，远处洁白海湾灯塔与随风起伏的芦苇草坡",
			"海滨清透高调日光，皮肤白皙通透零暗沉",
			"站在木栈道护栏边随性吹风望向镜头",
			"微广角环境人像，构图开朗有纵深", "清爽自由",
			[]string{"灯塔", "海风", "栈道"}, 86,
		},
		{
			"scene-cyber-recording-studio", "赛博录音棚与调音台", "both",
			"布满微光冷调氛围灯带的现代音乐制作棚，防喷麦、调音推子与监听屏幕虚化前景",
			"冷冽紫青与暖琥珀双色轮廓光，质感锐利高级",
			"摘下一侧监听耳机侧身看过来，状态灵动酷飒",
			"中近景透视视角，避免僵硬正面站桩", "炫酷动感",
			[]string{"录音棚", "女团工作", "赛博"}, 93,
		},
		{
			"scene-nordic-duplex-livingroom", "北欧阳光复式客厅", "both",
			"挑高白色旋转楼梯与大面积落地窗阳光客厅，米色布艺大沙发、黑胶机与抱枕散落",
			"透亮干净居家上午自然光，柔和零滤镜感",
			"窝在沙发抱枕边或靠在岛台边笑闹聊天",
			"贴近日常视角抓拍，空间舒适松弛", "居家温馨",
			[]string{"居家", "客厅", "团建"}, 85,
		},
		{
			"scene-vinyl-record-indie-shop", "复古黑胶唱片独立小店", "solo",
			"摆满彩色复古黑胶封套的木质唱片架与暖色工业风射灯，耳机试听墙在背景虚化",
			"复古胶片暖色氛围光配干净肌肤高光",
			"手里挑出一张唱片侧脸抬头露出狡黠笑意",
			"过肩或唱片架旁偷拍感构图", "复古摩登",
			[]string{"黑胶", "文艺", "探店"}, 84,
		},
		{
			"scene-glamping-twilight-lights", "星空露营天幕串灯长桌", "ensemble",
			"傍晚草坪露营白色天幕下，木质长桌摆满水果气泡饮，头顶暖黄串灯映出深蓝暮色",
			"露营串灯暖光加深蓝天幕冷调碰撞，氛围拉满",
			"全员围在长桌边举杯碰杯或偷抢桌上点心笑闹",
			"中景大视角同框合影，人群前后错落绝不拥挤", "热闹欢聚",
			[]string{"露营", "合影", "团建"}, 95,
		},
		{
			"scene-hk-neon-cha-chaan-teng", "港风霓虹复古冰室", "both",
			"经典绿色格纹卡座、玻璃桌面倒影与窗外霓虹灯招牌映衬下的复古风冰室",
			"怀旧王家卫式霓虹冷绿暖红对比光，面部干净通透",
			"半撑桌面等餐或互相吐槽挤眉弄眼抓拍",
			"卡座斜角偷拍构图，带前后纵深与桌面饮品", "复古故事感",
			[]string{"港风", "冰室", "夜宵"}, 83,
		},
		{
			"scene-sakura-riverside-walk", "樱花飘落河岸漫步堤道", "both",
			"春季盛开粉白樱花的河堤长廊，几瓣樱花随风轻掠过画面前景，远景城市铁桥与晴空",
			"春日柔润清透漫射晴光，自然通透零过度磨皮",
			"并肩漫步或单人停下抬头看向飘落花瓣后的瞬间回眸",
			"中近景清新抓拍构图，保留春日流动空气感", "唯美清甜",
			[]string{"樱花", "春日", "浪漫"}, 88,
		},
	}

	for _, sc := range seeds {
		tagsJSON, _ := json.Marshal(sc.tags)
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO visual_scenes (
				id, namespace, name, category, scene_prompt, lighting_hint, action_hint, camera_hint, mood_hint,
				tags_json, persona_ids_json, enabled, priority, created_at, updated_at
			) VALUES (?, 'default', ?, ?, ?, ?, ?, ?, ?, ?, '[]', 1, ?, ?, ?)
		`, sc.id, sc.name, sc.category, sc.scenePrompt, sc.light, sc.action, sc.camera, sc.mood, string(tagsJSON), sc.priority, nowValue, nowValue); err != nil {
			return fmt.Errorf("seed visual scene %s: %w", sc.id, err)
		}
	}
	return nil
}
