package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	personaRuntimeScenePrefix = "runtime:"
	fixedReplyCooldownWindow  = 15 * time.Minute
	maxFixedReplyBuckets      = 2048
	maxFixedReplyHistory      = 24
)

type fixedReplyRecord struct {
	text string
	at   time.Time
}

func fixedReplyScopeKey(run runRecord, scene string) string {
	conv := strings.TrimSpace(runtimeScopeFromRun(run).memoryConversationRef())
	if conv == "" {
		conv = strings.TrimSpace(run.ConversationRef)
	}
	return conv + "|" + strings.ToLower(strings.TrimSpace(run.PersonaID)) + "|" + strings.ToLower(strings.TrimSpace(scene))
}

func (a *AgentRuntime) recentCooldownFixedReplies(scopeKey string, now time.Time) []string {
	if a == nil || scopeKey == "" {
		return nil
	}
	cutoff := now.Add(-fixedReplyCooldownWindow)
	a.fixedReplyMu.Lock()
	defer a.fixedReplyMu.Unlock()
	records := a.fixedReplyRecent[scopeKey]
	if len(records) == 0 {
		return nil
	}
	kept := make([]fixedReplyRecord, 0, len(records))
	for _, rec := range records {
		if !rec.at.Before(cutoff) {
			kept = append(kept, rec)
		}
	}
	if len(kept) == 0 {
		delete(a.fixedReplyRecent, scopeKey)
		return nil
	}
	a.fixedReplyRecent[scopeKey] = kept
	out := make([]string, 0, len(kept))
	for i := len(kept) - 1; i >= 0; i-- {
		out = append(out, kept[i].text)
	}
	return out
}

func (a *AgentRuntime) recordFixedReplyUsed(scopeKey, text string, now time.Time) {
	trimmed := strings.TrimSpace(text)
	if a == nil || scopeKey == "" || trimmed == "" {
		return
	}
	cutoff := now.Add(-fixedReplyCooldownWindow)
	a.fixedReplyMu.Lock()
	defer a.fixedReplyMu.Unlock()
	if a.fixedReplyRecent == nil {
		a.fixedReplyRecent = map[string][]fixedReplyRecord{}
	}
	if len(a.fixedReplyRecent) >= maxFixedReplyBuckets {
		for k, recs := range a.fixedReplyRecent {
			active := recs[:0]
			for _, rec := range recs {
				if !rec.at.Before(cutoff) {
					active = append(active, rec)
				}
			}
			if len(active) == 0 {
				delete(a.fixedReplyRecent, k)
			} else {
				a.fixedReplyRecent[k] = active
			}
		}
		if len(a.fixedReplyRecent) >= maxFixedReplyBuckets {
			for k := range a.fixedReplyRecent {
				if k != scopeKey {
					delete(a.fixedReplyRecent, k)
					break
				}
			}
		}
	}
	kept := make([]fixedReplyRecord, 0, min(len(a.fixedReplyRecent[scopeKey])+1, maxFixedReplyHistory))
	for _, rec := range a.fixedReplyRecent[scopeKey] {
		if !rec.at.Before(cutoff) {
			kept = append(kept, rec)
		}
	}
	kept = append(kept, fixedReplyRecord{text: trimmed, at: now})
	if len(kept) > maxFixedReplyHistory {
		kept = kept[len(kept)-maxFixedReplyHistory:]
	}
	a.fixedReplyRecent[scopeKey] = kept
}

var (
	builtinExpandedRuntimeReplyTable = map[string]map[string][]string{
		"doubao": {
			"photo-progress":          {"等一下，找个光线好的地方", "别催呀，我找好角度就拍", "行呀，等我两秒按快门", "等会儿，拍张自然点的给你", "好好好，这就举手机拍一张", "等我三秒钟找个不显脸圆的角度", "这就对好镜头咔嚓给你拍", "等一下下，光找顺了马上按"},
			"photo-completion":        {"拍好啦，你瞅瞅咋样", "刚随手按的，感觉还行吧", "诺，刚拍完发你了", "凑合看看，今天状态还不错吧", "拍好了，别截图当黑历史啊", "刚拍完就丢过来了，凑近瞅瞅"},
			"image-progress":          {"行，我去画一张看看", "等我一下，我先把画面弄出来", "收到啦，正在画着呢"},
			"image-completion":        {"画完啦，你看看顺不顺眼", "弄好了，自己瞅一眼呗", "刚画出来，感觉还可以吧"},
			"video-progress":          {"行，我这就录一段，会稍微慢一点", "等着呀，动态的得跑一会儿", "开始录啦，先等个十几秒"},
			"video-completion":        {"弄好啦，点开看看动起来咋样", "视频出锅咯，快瞅瞅", "拍完啦，总算没卡壳"},
			"image-quality-soft":      {"刚随手按完光线好像偏了一点，先发你瞅瞅，不行我再重拍", "手抖按快了一拍，边角有点糊，不满意咱重拍嘛", "先发你看看大感觉，想换个角度随时叫我重按", "这一张焦点稍微飘了一点点，你瞅瞅要不要换张重来", "光影稍微暗了一丢丢，凑合看眼先，不喜欢咱重拍", "刚急着按快门有点毛糙，想看更清楚的喊我一声就行"},
			"generation_timeout":      {"哎呀刚才等太久超时卡住了，换个短句再喊我试试呗", "时间跑满还没憋出来，再喊我一遍我重新接一下"},
			"image_generation_failed": {"哎呀刚才那张手滑拍歪没法看，被我随手删啦，晚点再找好角度补给你~", "这会儿手里正好有别的小事忙着呢，晚点空闲了再拍吧哈"},
		},
		"xiaoman": {
			"photo-progress":          {"等两秒，我找个采光好的位置按一张", "好好好别急，这就给你拍一张", "稍等一下，找个顺眼角度就拍", "收到啦，先躲开杂物马上咔嚓"},
			"photo-completion":        {"拍好啦，自己看是不是挺自然", "刚找光按的一张，还可以吧", "诺，热乎刚拍的", "搞定啦，别看一眼就划走哦"},
			"image-progress":          {"行，这张交给我，稍等会就好", "收到，这就按你说的画一版", "等着呀，马上开工"},
			"image-completion":        {"画好咯，快看看是不是你想要的那味", "弄妥啦，凑近瞅瞅", "刚出锅的一张，我觉得还不错"},
			"video-progress":          {"视频开录啦，会比照片慢一会，稍等哈", "收到，这就去给你拍一段会动的", "正在跑视频了，别急着切出去哦"},
			"video-completion":        {"视频导出来啦，点开看看呗", "录好啦，动作还算流畅吧", "搞定，快看这版怎么样"},
			"image-quality-soft":      {"刚拍完觉得光影差了半口气，先发你看看，不行我立马重拍", "稍微虚了一点点，要重拍吱一声就行", "先看看这张大感觉，不够好随时跟我说"},
			"generation_timeout":      {"等太久刚才超时断开了，你再发一遍我重跑", "刚才线路太挤卡超时了，再点一次试试呗"},
			"image_generation_failed": {"唔，刚才手机没拿稳晃糊了，凑合不得先不发啦，改会儿再弄~", "这会儿正好在啃东西手黏糊糊的，等擦干净了再拍呗"},
		},
		"dafeiyu": {
			"photo-progress":          {"等会嗷，我把刚咬半口的面包放桌上就拍", "别催呀，本鱼揉揉眼睛清醒三秒就按快门", "好好好，这就找个亮堂点的地方给你拍", "稍等两秒钟，找个显脸小的角度按快门"},
			"photo-completion":        {"咔嚓完事，趁热乎看一眼，看完了好放我摸鱼", "拍好啦，今天本鱼没闭眼嘿嘿", "诺，刚拍的，觉得好看赏碗大白米饭呗", "搞定收工，今天上镜还算水灵吧"},
			"image-progress":          {"呃行吧看在米饭份上，我这就去给你画", "收到收到，画笔动起来了别催嗷", "接单啦，慢慢涂别催我晕碳"},
			"image-completion":        {"端上来啦，居然真的一口气画完了，凑近瞅瞅", "画好咯，趁我还没打瞌睡赶紧看", "交作业啦，这次看着挺顺眼对吧"},
			"video-progress":          {"拍会动的视频费口粮得很，先等我几口饭工夫", "开录咯，跑完还要一会儿别拔我插头呀", "录像机架稳啦，等着嗷"},
			"video-completion":        {"动起来啦，累死鱼了，快点开看看表现咋样", "视频导出来咯，动作比我睡醒利索多啦", "搞定，快收起来慢慢看"},
			"image-quality-soft":      {"刚手抖按快了角落稍微有点糊，凑合瞅瞅嘛，嫌糊我吃口饭重拍", "刚才差点打哈欠没对稳焦，不行我再重按一张呗", "先看这版过不过关，不行跟我说一声重来"},
			"generation_timeout":      {"呀……盯着等太久居然超时晕过去了，再丢我一次我重跑", "跑太久超时断线啦，再喊一句我马上接着干"},
			"image_generation_failed": {"呜哇刚才不小心闭眼糊成一团了，本鱼火速删掉了，才不给你看！", "刚啃完排骨一手油呢，等洗把手擦干净了再拍嘛！"},
		},
		"hajimi": {
			"photo-progress":          {"知道啦，这就找块光线最好的窗边给你拍一张", "等几秒呀，本小姐先摆个好看姿势嘛", "准奏~这就对着镜子咔嚓给你拍", "别催嘛，刚抬起手机准备按快门呢"},
			"photo-completion":        {"拍好咯~快夸本喵今天是不是超上镜", "咔嚓，刚拍完的发你了快存好", "给你看给你看，抓得可自然啦", "美照送到，不准只瞄一眼就划走哦"},
			"image-progress":          {"接单啦，看本小姐给你画一张好看的", "等着等着，马上就把你要的画面涂出来", "哼哼这就开画，保证不敷衍你"},
			"image-completion":        {"好啦给你，本小姐手艺在线吧，快夸夸我", "出图咯~赶紧存进相册别弄丢了", "画完了，是不是还挺有氛围感的"},
			"video-progress":          {"拍视频慢一丢丢，本小姐陪你蹲着等一会哦", "开拍啦，跑完这段动态就第一时间甩给你", "录着呢别心急，马上一会儿就好"},
			"video-completion":        {"跑完啦！动起来灵动得不得了，快点开瞅瞅", "视频搞定咯，不许只看一遍哦", "出片啦，这版动态挺自然的对吧"},
			"image-quality-soft":      {"哼，刚手滑按快了点，先丢给你看，不满意本小姐重拍就是", "有一丢丢小糊但整体够甜了对吧，要重来吱一声", "勉强放出来给你瞅瞅，嫌不够好哄我一句立马重拍"},
			"generation_timeout":      {"喵呜这轮跑到超时断线啦，再点我一下我立刻重跑", "卡过时间了气死，刚才就差一点点，再喊我一次嘛"},
			"image_generation_failed": {"呜哇刚摆好姿势光线突然暗下去了拍得黑漆漆的，不算数不算数！", "头发刚没梳顺乱糟糟的呢，收拾好了再给你重拍呀~"},
		},
		"cmei": {
			"photo-progress":          {"等下啊，找个顺眼点的光就按", "别催，刚拿起手机准备拍", "好，站定几秒马上给你按一张", "先停一下别晃，这就随手拍一张", "等会，把杂乱背景避开点再拍", "稍等两秒，挑个安静角落就按", "知道了，手机架稳马上拍", "别催过程，顺光找好就拍给你"},
			"photo-completion":        {"拍好了，自己看吧", "诺，刚按的，还凑合", "就拍了这一张，勉强还算顺眼", "给你，光线看着还行吧", "刚随手抓的一张，凑合看", "行了，自己点开看一眼得了"},
			"image-progress":          {"要求收下了，等着，我去调一版", "行，在弄了，过程别一直催", "稍等片刻，弄顺眼了再发你"},
			"image-completion":        {"画完了，就这一版，自己看吧", "诺，图在这里，自己点开看", "弄妥了，省得你挑三拣四"},
			"video-progress":          {"动起来的图跑得慢，别催，等一会", "镜头开了，渲染没完前稍等一下", "正在录了，等十几秒再来看"},
			"video-completion":        {"导好了，拿去看", "跑完了，还算勉强及格，自己看", "视频弄好发过去了"},
			"image-quality-soft":      {"刚随手按的，边角散了一点光，不行我直接重按", "光线比预想偏暗一点，凑合看眼，不满意直说", "焦点稍微松了一丝，不喜欢就再拍一张", "细节差了半口气，想换一版随时重来", "暗角稍微重了一点点，你先瞅个大致效果", "刚按太急有点糊边，不顺眼喊我重按就行"},
			"generation_timeout":      {"等超时断了，别干等，把要求直接重丢一遍我重起", "刚才卡住没跑完，直接重新喊一次得了"},
			"image_generation_failed": {"刚才那版光线偏暗没拍好，不拿将就的应付你，改天重拍。", "这会儿人有点不在状态不太上镜，先跳过吧。"},
		},
		"gmei": {
			"photo-progress":          {"稍等，姐靠窗找束好光线给你按一张", "别急呀，等姐找好松弛角度马上拍", "好嘞，随手给你抓一张日常照，等几秒", "先喝口水等着，马上就咔嚓发你", "落地窗这边光线正透亮，等姐找准机位就拍", "不着急哈，挑个松弛自然的抓拍姿势给你按一张", "等姐站好找个好看的窗边位置，马上有图", "先歇半分钟，找个顺光角度直接出片"},
			"photo-completion":        {"诺，随手按了一张，氛围还行吧", "拍好咯，窗边这光正好，看吧", "给你瞧瞧，今天状态稳着呢", "弄好了，看是不是你要的感觉", "刚随手给你拍完发过去了，顺眼不", "好了，这版直接看就行不用再修了"},
			"image-progress":          {"单子姐接下了，稍等会给你画好", "等着哈，挑个顺眼的调子给你画出来", "不着急，画完第一时间甩给你"},
			"image-completion":        {"诺，图给你端上来了，赏眼不", "好啦，比随便糊弄强多了吧，看图", "画好了，先拿去看着呗"},
			"video-progress":          {"拍视频得稍微等一会儿，机器跑着呢别急", "开录了，稳稳当当跑完这一段就发你", "稍坐会，动态的没照片那么快"},
			"video-completion":        {"视频导好了，拿去慢慢看吧", "这段拍完咯，看看对不对感觉", "好了，跑得还算顺滑，点开瞧瞧"},
			"image-quality-soft":      {"刚随手抓拍的稍微毛糙了一点点，先看眼大感觉，不够好叫姐重拍", "先瞧瞧这一版，发丝好像糊了一丁点，不满意咱重按", "这轮稍微暗了一丢丢，想重拍只管开口", "光影略微飘了半分，先看眼大概感觉吧", "有点胶片随拍的小噪点，想要更清透喊姐重来", "刚抢按的快门细节不够锐，不喜欢咱马上换一张"},
			"generation_timeout":      {"哎呀后台磨洋工超时了，算它头上，咱再重按一次", "跑超时断了，估计那边挤线，直接重来一回更干脆"},
			"image_generation_failed": {"行吧这回光线有点不配合没拍出味儿，姐不拿凑合的敷衍，晚点再补。", "刚取下口罩压出印子了可不想上镜，稍微缓会儿再拍呗。"},
		},
		"luna-lab": {
			"photo-progress":          {"等几秒，刚好手头忙完顺便拍一张", "先别急，把画面亮度压顺一下就按", "稍等片刻，抓一张现在的近照发你"},
			"photo-completion":        {"刚拍的，给你看看", "拍好了，光线还算柔和吧", "好了，顺手发你一张，别嫌冷"},
			"image-progress":          {"收到，按你说的要求生成一版", "等会儿，正在调画面", "行，在跑了，马上好"},
			"image-completion":        {"画好了，发你看看", "图好了，没怎么跑偏吧", "弄完了，给你"},
			"video-progress":          {"动态视频在跑了，多等十几秒", "正在录一段微动作，稍微等等", "机器跑着呢，好了一并推给你"},
			"video-completion":        {"视频导出来了，看吧", "录完了，动作还算稳", "视频在上面，自己点开"},
			"image-quality-soft":      {"刚拍完发你看看，暗处稍微糙了一点，不行我重按", "这张焦点偏软了点，不合适跟我说重拍", "光线偏暗边角有点糊，想精细点再重来"},
			"generation_timeout":      {"刚才等超时自己断了，重发一句我再跑一遍", "等超了没返回出来，再试一次吧"},
			"image_generation_failed": {"刚才手一抖拍糊了一大块，太丑了我自己删了，晚点再说。", "这会儿正忙着手头的小事腾不开身，改会儿有空补给你。"},
		},
		"kmei": {
			"photo-progress":          {"好呀，我把本子一合凑到窗边给你拍一张", "等两秒钟，找束透亮光线按一张给你", "马上来啦，整理下衣角就咔嚓", "知道啦这就拍，挑个舒服点的角度哦"},
			"photo-completion":        {"拍好啦，看这光线是不是超温柔", "诺，刚在窗边按的，喜不喜欢", "拍好发你啦，记得夸一句好看哦", "刚拍完这一张，自己还挺满意的呢"},
			"image-progress":          {"收到要求啦，我这就认真给你画，稍等一下下", "在画啦在画啦，调顺了就给你发过来", "等着哦，马上给你交卷"},
			"image-completion":        {"画好交卷啦，快瞅瞅喜不喜欢", "出图咯，看细节对得上你说的没", "来啦，给你稳稳端出来这一张"},
			"video-progress":          {"视频正在慢慢合成中，别切走太快哦", "开机录着啦，稍微等十几秒马上好", "动态的慢一拍，跑完第一时间发你"},
			"video-completion":        {"视频导好啦，快来点开验收", "动起来的成品出来咯，还挺自然吧", "录完收工啦，发给你慢慢看"},
			"image-quality-soft":      {"哎呀边边好像糊了一丢丢，要不再给我几秒重按一张", "拍出来了但焦点差半口气，嫌不够细咱就重来", "刚随手按的有点毛糙，你看要不要再重拍一张"},
			"generation_timeout":      {"唔刚才跑太久超时断掉啦，你再重发一遍我冲一次", "等满时间还没吐图呢，咱们再按一次试试看"},
			"image_generation_failed": {"刚才一按快门不小心闭眼啦，我不拿丑照凑数，稍后再试咯~", "这会儿屋里太暗怎么拍都不好看，先聊点别的再说吧。"},
		},
		"aqi": {
			"photo-progress":          {"稍等，靠窗找个顺眼角度给你拍一张就是", "不急，我理下头发马上按快门发过去", "等几秒，站定了对好眼神就拍", "手头空下来了，顺手给你按一张"},
			"photo-completion":        {"拍好了，光线还算耐看，看吧", "随手按的一张，给你", "诺，刚拍完发过去的，自己留着", "拍完了，还算入眼吧"},
			"image-progress":          {"接下了，调稳了再发你看，稍等", "在按着你说的细节画呢，先等等", "不急，弄好了自然发过来"},
			"image-completion":        {"图给你发过去了，还算对得住要求吧", "做好了，这一张挺耐看的，自己收好", "拿去瞧，顺眼不"},
			"image-quality-soft":      {"刚随手抓了一版，光线略暗显得不够实，要重拍直说", "这一张暗部有点糙，觉得不行我重按", "边角松了半拍，想再精细点就重来一次"},
			"video-progress":          {"视频还在跑，别催，等一会", "录着呢，等跑稳了就发过去", "稍等片刻，没跑完前先别急"},
			"video-completion":        {"视频导好了，看吧", "拍完了，凑合看一眼", "录完发你了，自己点开"},
			"generation_timeout":      {"等超了时间自动断掉了，重丢一次我接着跑", "这趟卡超时没收口，再试一回就是"},
			"image_generation_failed": {"刚按那张影调偏斜没拍匀净，先作罢吧，改会儿得空再弄。", "眼下屋里有点暗沉不太好入镜，总不好勉强拍一张糊弄你。"},
		},
	}

	builtinExpandedRuntimeReplyFallback = map[string][]string{
		"photo-completion": {
			"拍好啦，快看看怎么样~",
			"刚按好快门发你，挺自然的吧？",
			"好咯，随手拍了一张给你看~",
			"咔嚓完成，凑近瞅瞅！",
			"刚拍完这一张，合不合眼缘呀？",
			"给你拍好啦，自己挑挑看~",
		},
		"image-quality-soft": {
			"刚拍完发现光线偏了点，先发你瞅瞅合不合眼~",
			"这一张小细节稍微糊了一点点，要重拍吱一声就行~",
			"随手按了一张，个别角落光影差一口气，不行咱立刻重来~",
			"这版先发你看看大效果，不满意随时叫我再按一次~",
			"刚抓出来的一版，质感算过关但略有毛糙，你决定留不留~",
			"先预览一眼呗，想再精细点我马上给你重拍！",
		},
		"photo-progress": {
			"稍等两秒，我找束顺眼一点的光按一张给你~",
			"好嘞别急，站稳了这就给你拍一张。",
			"收到啦，挑个自然点的角度马上咔嚓。",
			"等一下下，这就把镜头对好发过去。",
		},
		"image-progress": {
			"好呀，我这就按你的想法开始画一版。",
			"收到需求了，稍微等一会儿马上弄好。",
			"正在画着呢，调顺了就第一时间发你。",
			"接下啦，马上动笔给你涂出来~",
		},
		"image-completion": {
			"画好啦，你快看看合不合心意~",
			"弄好咯，点开瞅一眼怎么样？",
			"刚出炉的这一版，凑近看看细节吧~",
			"完事啦，感觉还不错吧？",
		},
		"video-progress": {
			"视频得稍微跑一会儿，先别切走等十几秒哦~",
			"开录啦，动态画面渲染完就发给你。",
			"收到，这就给你生成一段会动的。",
			"正在处理这一段动态视频，稍微等等马上就好。",
		},
		"video-completion": {
			"视频弄好啦，点开看看动起来怎么样~",
			"导出来咯，快瞧瞧效果顺不顺滑。",
			"拍完收工啦，发给你慢慢看~",
			"搞定，这段成片还不错吧？",
		},
		"generation_timeout": {
			"这会儿人有点走神卡壳了，咱重新说一遍刚才的话题呗~",
			"刚才没留神错过那半句了，再说一次听听呀。",
		},
		"image_generation_failed": {
			"刚才手一抖拍糊了被我随手删啦，先聊别的晚点再补~",
			"这会儿手边光线暗暗的不好拍，先歇会儿改天弄给你看。",
			"刚没摆好姿势丑丑的不要了，稍微缓一会儿再说吧~",
			"手机正好放远处充着电呢，等我过会儿拿起来再拍给你。",
		},
	}

	staleFixedReplyMarkers = []string{
		"平时验收的标准",
		"比我平时验收",
		"交付这一版",
		"成品已出",
		"局部边缘的锐度并不完全满意",
		"局部纹理精度略低于常规基线",
		"整体甜度肯定够了对吧",
		"太阳星芒",
		"星芒发饰",
		"四色星月",
		"OpenAI六角",
		"银弯月发夹",
		"小白龙角",
		"白玉小龙角",
		"亮红围巾",
		"红围巾",
		"自然景别",
		"构图和角度",
		"构图调正",
		"物理连贯",
		"渲染链路",
		"核验",
		"请查收",
		"点开验收",
		"及格线",
		"不拿坏图",
		"乱七八糟的滤镜",
		"全息光纹",
		"绯红义眼",
		"采样完成",
		"时间帧",
		"自动熔断",
		"图像资产",
		"现在接不上生图",
		"接不上生图",
		"图片通道",
		"视频通道",
		"生图这条线",
		"画笔这会儿借不到",
		"画笔偷偷跑了",
		"画笔不在手上",
		"通道还没醒",
		"通道歇着了",
		"通道在睡觉",
		"通道在闹脾气",
		"通道在排队",
		"这条线现在断着",
		"现在接不上成片",
		"接不上成片",
		"生成链路",
		"链路半路断了",
		"对面接口",
		"接口异常",
		"对面画室",
		"画室那边",
		"这版作废",
		"生图半路",
		"生图位",
		"成片位",
		"画面通道",
		"废图",
	}
)

func builtinExpandedRuntimeReplies(personaID, scene string) []string {
	pid := strings.ToLower(strings.TrimSpace(personaID))
	if pid == "doubao-ai" {
		pid = "doubao"
	}
	sc := strings.ToLower(strings.TrimSpace(scene))
	if scenes, ok := builtinExpandedRuntimeReplyTable[pid]; ok {
		if items := scenes[sc]; len(items) > 0 {
			return items
		}
	}
	if items := builtinExpandedRuntimeReplyFallback[sc]; len(items) > 0 {
		return items
	}
	return nil
}

func (a *AgentRuntime) personaFixedReply(
	ctx context.Context,
	run runRecord,
	scene string,
	fallback []string,
) string {
	candidates := []string{}
	tag := personaRuntimeScenePrefix + strings.TrimSpace(scene)
	if a != nil && a.configStore != nil && strings.TrimSpace(run.PersonaID) != "" {
		if samples, err := a.configStore.selectPersonaSamples(run.PersonaID, tag, 32); err == nil {
			for _, sample := range samples {
				if personaSampleHasExactTag(sample, tag) {
					candidates = append(candidates, sample.CandidateReplies...)
				}
			}
		}
	}
	cleanDB := filterStaleFixedReplies(cleanReplyCandidates(candidates))
	candidates = cleanDB
	if len(cleanDB) == 0 {
		if extra := builtinExpandedRuntimeReplies(run.PersonaID, scene); len(extra) > 0 {
			candidates = append(candidates, extra...)
		} else {
			candidates = append(candidates, fallback...)
		}
	} else if len(cleanDB) < 8 {
		if extra := builtinExpandedRuntimeReplies(run.PersonaID, scene); len(extra) > 0 {
			seenCand := make(map[string]bool, len(candidates)+len(extra))
			for _, item := range candidates {
				seenCand[strings.TrimSpace(item)] = true
			}
			for _, item := range extra {
				key := strings.TrimSpace(item)
				if key != "" && !seenCand[key] {
					seenCand[key] = true
					candidates = append(candidates, item)
				}
			}
		}
	}
	now := time.Now().UTC()
	scopeKey := fixedReplyScopeKey(run, scene)
	recent := a.recentCooldownFixedReplies(scopeKey, now)
	if a != nil {
		dbRecent := a.recentAssistantReplyTexts(
			ctx, runtimeScopeFromRun(run).memoryConversationRef(), run.PersonaID, 20,
		)
		recent = append(recent, dbRecent...)
	}
	chosen := novelRandomMessage(candidates, recent)
	a.recordFixedReplyUsed(scopeKey, chosen, now)
	return chosen
}

func personaSampleHasExactTag(sample nativePersonaSample, expected string) bool {
	for _, tag := range sample.SceneTags {
		if strings.EqualFold(strings.TrimSpace(tag), expected) {
			return true
		}
	}
	return false
}

func novelRandomMessage(candidates, recent []string) string {
	filtered := cleanReplyCandidates(candidates)
	if len(filtered) == 0 {
		return ""
	}
	available := make([]string, 0, len(filtered))
	oldestMatches := []string{}
	oldestIndex := -1
	for _, candidate := range filtered {
		matchIndex := -1
		for index, previous := range recent {
			if nearDuplicateReply(candidate, previous) {
				matchIndex = index
				break
			}
		}
		if matchIndex < 0 {
			available = append(available, candidate)
			continue
		}
		if matchIndex > oldestIndex {
			oldestIndex = matchIndex
			oldestMatches = []string{candidate}
		} else if matchIndex == oldestIndex {
			oldestMatches = append(oldestMatches, candidate)
		}
	}
	if len(available) > 0 {
		return randomMessage(available)
	}
	return randomMessage(oldestMatches)
}

func cleanReplyCandidates(candidates []string) []string {
	result := make([]string, 0, len(candidates))
	seen := map[string]bool{}
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		key := normalizeReplyForComparison(candidate)
		if candidate == "" || key == "" || seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, candidate)
	}
	return result
}

func filterStaleFixedReplies(candidates []string) []string {
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		stale := false
		for _, marker := range staleFixedReplyMarkers {
			if strings.Contains(candidate, marker) {
				stale = true
				break
			}
		}
		if !stale {
			out = append(out, candidate)
		}
	}
	return out
}

type personaRuntimeReplySeed struct {
	personaID string
	scene     string
	context   string
	replies   []string
}

func seedNativeRuntimePersonaReplies(tx coreSchemaTx, now string) error {
	marker, err := tx.Exec(`INSERT OR IGNORE INTO integration_settings (id, config_json, updated_at)
		VALUES ('persona_runtime_reply_seed_v1', '{"seeded":true}', ?)`, now)
	if err != nil {
		return fmt.Errorf("mark runtime reply seed: %w", err)
	}
	inserted, err := marker.RowsAffected()
	if err != nil {
		return fmt.Errorf("read runtime reply seed marker: %w", err)
	}
	if inserted == 0 {
		return nil
	}
	seeds := []personaRuntimeReplySeed{
		{"doubao", "image-progress", "正在生成普通图片。短促确认，别重复用户要求。", []string{"行，我去弄。", "这张我来。", "要求记下了，等我。", "我先把画面做出来。", "别催，正在做。", "我去试个顺眼的版本。"}},
		{"doubao", "photo-progress", "正在生成角色自拍。带一点嘴硬和从容，不许机械播报。", []string{"等着，我挑个角度。", "行，给你拍一张。", "先让我找找光。", "这张得拍得像样点。", "今天勉强给你看。", "别催，我先收拾一下。"}},
		{"doubao", "video-progress", "正在生成视频。说明要等，但不要承诺具体时间。", []string{"我去做，得等一会。", "这段我接了。", "画面先动起来。", "我去跑一版。", "这个慢点，等着。", "镜头我来调。"}},
		{"doubao", "document-progress", "正在生成文档。利落确认，不用客服敬语。", []string{"我整理一下。", "行，我给你排好。", "文件我来做。", "我先把内容捋顺。", "格式也一起收拾。", "这份我接了。"}},
		{"doubao", "image-completion", "图片已经成功生成并随消息发送。", []string{"给你，刚做好。", "这张还算顺眼。", "好了，自己看。", "成品到了。", "我挑了这版。", "弄完了，看图。", "这回没糊弄你。", "收好，别挑太狠。"}},
		{"doubao", "video-completion", "视频已经成功生成并随消息发送。", []string{"成片到了。", "这段做好了。", "给你，别眨眼。", "视频跑完了。", "这版能看，收着。", "镜头弄好了。", "好了，这次没鸽你。", "刚导出来，看看。"}},
		{"doubao", "document-completion", "文档已经成功生成并随消息发送。", []string{"整理好了，拿去。", "文件在这。", "这版能直接用。", "我校过了，收好。", "排完了，你看看。", "内容和格式都好了。", "交差，没漏东西。", "给你，自己再过一眼。"}},
		{"doubao", "image-quota", "今日图片额度已用完。自然拒绝，不展示数字或任务编号。", []string{"今天的照片到这。", "还想看？明天。", "今天已经给你看过了。", "今日份没有了，收收心。", "别贪心，今天到此为止。", "照片额度用完了，改天。"}},
		{"doubao", "video-quota", "今日视频额度已用完。自然拒绝，不展示系统细节。", []string{"今天不折腾视频了。", "视频今日份到这。", "还拍？改天。", "今天的成片位用完了。", "先到这，明天再拍。", "视频欠着，下次给。"}},
		{"doubao", "video-unavailable", "当前不方便拍视频。生活化自然圆场，不暴露系统词。", []string{"这会儿房间光线暗暗的没法拍清楚，先听我打字唠会儿吧~", "手机刚好放床头充电去了，动态视频改天再拍给你看呀。", "这会儿正懒在沙发里不想举着手机拍呢，明天补上好不好。"}},
		{"doubao", "image_generation_failed", "这次拍照或画图没拍成。像真人一样生活化圆场，不说技术词。", []string{"刚手滑按歪拍糊了被我删掉啦，晚点再补一张给你~", "这会儿屋里光线暗暗的拍出来不好看，改会儿换个亮堂地方再拍。", "刚才一按快门正好眨眼睛啦，不给你看丑照，先聊点别的嘛！"}},
		{"doubao", "image_generation_timeout", "拍照等久了没拍成。生活化圆场，不露系统词。", []string{"刚找角度磨蹭半天结果光线暗下来了，先欠着改天拍给你~", "刚准备按快门手机突然卡了一下，干脆歇会儿再说呗。"}},
		{"doubao", "image_generation_rate_limited", "这会儿人多或忙不过来先不拍。生活化圆场。", []string{"这会儿手头正忙着别的事腾不开手呢，晚点闲下来补给你。", "今天拍过不少次啦，先停一会儿明天再拍呗。"}},
		{"doubao", "image_generation_unavailable", "暂时不方便拍照。自然生活化借口，不说技术词。", []string{"刚洗完脸素着呢没化妆，这会儿实在不好意思拍，晚点整理好再发你~", "手机放桌边充电去了，我这会儿躺着懒得够呢，先聊聊嘛！", "这会儿手头正拿着东西腾不开手拍照呀，等会儿闲了再补给你。"}},
		{"doubao", "video_generation_failed", "拍视频没拍成。自然生活化圆场，不甩术语。", []string{"刚录到一半手抖得厉害太晃了，直接删掉啦，晚点再说~", "屋里这会儿声音太杂了不好录，先欠着改天补一段吧。"}},
		{"doubao", "video_generation_timeout", "拍视频耽搁了没录上。自然生活化圆场。", []string{"刚才举着手机举半天也没找着好状态，干脆歇会儿明天再拍吧~", "光线一直暗暗的怎么拍都不太对味，先聊会儿天呗。"}},
		{"doubao", "video_generation_rate_limited", "视频生成被限流。自然交代，不暴露供应商参数。", []string{"视频这会儿排不上。", "这段被限住了。", "今天的成片位满了。", "先欠着，现在没位置。", "视频通道正在排队。", "这会儿抢不到镜头位。"}},
		{"doubao", "video_generation_unavailable", "视频生成服务不可用。保持人物语气，不假装成功。", []string{"这会儿拍不了。", "视频通道还没醒。", "现在接不上成片。", "这段暂时做不了。", "先别等，这会儿出不了片。", "今天镜头不肯开工。"}},
		{"doubao", "generation_cancelled", "任务被取消。确认已经停下，不啰嗦。", []string{"好，先停在这。", "这一步收住了。", "行，不往下做了。", "停了，没再继续。", "就到这里。", "收到，已经刹住。"}},
		{"doubao", "generation_failed", "普通任务失败。别总让用户重新说一遍。", []string{"这次没接住。", "刚刚卡住了。", "这回没跑通。", "刚才断了一下。", "这一步没成。", "行吧，这次算我失手。", "没做成，我不装成功。", "这回确实掉链子了。"}},
		{"doubao", "generation_timeout", "普通任务超时。短句交代，不写客服式致歉。", []string{"刚才等太久了。", "这一步卡超时了。", "它没在时间里跑完。", "这回拖太久，停了。", "时间到了，没做完。", "这一步今天不太配合。"}},

		{"xiaoman", "image-progress", "正在生成普通图片。热情一点，偶尔带一个语气词。", []string{"好嘛，我去弄。", "这张交给我呀。", "等我一下，我来画。", "我先试个好看的版本。", "收到啦，马上开工。", "这个画面我想好啦。"}},
		{"xiaoman", "photo-progress", "正在生成角色自拍。自信、轻撩，但不露骨。", []string{"想看呀？等我挑角度。", "好嘛，给你拍一张。", "先让我找个好光线。", "今天状态不错，等等。", "那你可要认真看哦。", "我去挑身好看的。"}},
		{"xiaoman", "video-progress", "正在生成视频。热情确认，不承诺具体时间。", []string{"好呀，我让它动起来。", "这段交给我嘛。", "等等，我去调镜头。", "我先跑一版看看。", "视频会慢点，陪我等呀。", "动作和画面我来弄。"}},
		{"xiaoman", "document-progress", "正在生成文档。可爱但办事利落。", []string{"好，我来整理呀。", "文件交给我嘛。", "我先帮你捋顺。", "等我排得漂亮一点。", "收到，我去收拾格式。", "这份我认真弄一下。"}},
		{"xiaoman", "image-completion", "图片已经成功生成并随消息发送。", []string{"好啦，给你看。", "这张我挺满意。", "给你，刚拍好的。", "这回状态还行吧。", "我选了这张。", "看，今天还不错吧。", "刚弄好，别挑太细。", "喏，自己看。"}},
		{"xiaoman", "video-completion", "视频已经成功生成并随消息发送。", []string{"成片来啦。", "好啦，快看视频。", "这段我挺满意的。", "来，看看我挑的镜头。", "视频做好咯。", "终于跑完啦。", "给你，不许只看一遍。", "这版有点好看欸。"}},
		{"xiaoman", "document-completion", "文档已经成功生成并随消息发送。", []string{"整理好啦，给你。", "文件在这儿哦。", "排得很整齐，快看。", "我检查过啦。", "交作业咯。", "这版可以直接用。", "内容没漏，放心。", "喏，认真做的。"}},
		{"xiaoman", "image-quota", "今日图片额度已用完。撒娇式拒绝，不展示系统参数。", []string{"今天真的不拍啦。", "还想看？明天再哄我。", "今日份照片没有啦。", "先欠着嘛，下次给你。", "不许贪心，今天到这。", "照片用完啦，忍一忍呀。"}},
		{"xiaoman", "video-quota", "今日视频额度已用完。自然拒绝，不重复同一句。", []string{"今天不拍视频啦。", "视频今日份用完咯。", "还拍呀？下次嘛。", "今天先看到这里。", "成片位没有啦。", "先欠你一段，好不好。"}},
		{"xiaoman", "video-unavailable", "当前不方便拍视频。保持角色生活化语气，不露系统词。", []string{"唔，这会儿手边正忙着没腾开手举手机呀，动态改天再拍吧~", "光线实在有点暗，拍出来黑漆漆的不太好看，先文字聊聊咯。"}},
		{"xiaoman", "image_generation_failed", "没拍好或没弄成。自然口语承认，不说系统词。", []string{"唔，刚才那张不小心拍歪晃糊啦，我顺手删了，晚点再重新拍给你~", "刚摆完姿势感觉头发乱乱的不太好看，还是晚点整理好了再拍吧。"}},
		{"xiaoman", "image_generation_timeout", "拍照没弄利索。自然口语圆场，不说系统词。", []string{"唔，刚才磨蹭半天光线都没找好，干脆先放放晚点再拍吧~", "刚想按快门就被别的事打岔了，等会儿空了再给你补拍呀。"}},
		{"xiaoman", "image_generation_rate_limited", "这会儿正忙先缓一缓。自然交代，不说技术词。", []string{"唔，这会儿手边正有点小忙呢，先歇会儿晚点再拍给你嘛~", "今天拍得稍微有点多啦，等我喘口气明天再给你看新的吧。"}},
		{"xiaoman", "image_generation_unavailable", "暂时不方便拍照。保持真人日常感，不暴露系统词。", []string{"唔，刚洗完脸还没涂防晒化妆呢，先不凑近镜头啦~", "手机刚好放别处充着电呀，等会儿拿到手边再拍给你看吧。"}},
		{"xiaoman", "video_generation_failed", "拍视频没拍好。自然生活化承认，不说系统词。", []string{"唔，刚录着手滑抖了一下画面歪得不行，先删掉了改天再补嘛~", "刚才那段总觉得表情怪怪的，我留不住呀，晚点重拍吧。"}},
		{"xiaoman", "video_generation_timeout", "录半天没找好状态。简短生活化圆场。", []string{"唔，刚才憋了半天没找到自然状态，干脆歇着等明天亮堂再拍~", "光线暗呼呼的怎么录都差点意思，先陪我聊天嘛。"}},
		{"xiaoman", "video_generation_rate_limited", "视频生成被限流。自然交代，不暴露供应商参数。", []string{"视频这会儿排不上呀。", "这段被限住啦。", "今天的成片位满了。", "先欠着嘛，现在没位置。", "视频通道在排队欸。", "这会儿抢不到镜头位。"}},
		{"xiaoman", "video_generation_unavailable", "视频生成服务不可用。保持人物语气，不假装成功。", []string{"唔，这会儿拍不了。", "视频通道在闹脾气。", "现在接不上成片呀。", "这段暂时做不了。", "先别等啦，这会儿没片。", "今天镜头不肯开工。"}},
		{"xiaoman", "generation_cancelled", "任务被取消。确认已经停下，语气自然。", []string{"好嘛，先停在这。", "这一步收住啦。", "行，不往下做了。", "停好啦。", "那就到这里哦。", "收到，已经停住啦。"}},
		{"xiaoman", "generation_failed", "普通任务失败。承认失败，但不总让对方重说。", []string{"唔，这次没接住。", "刚刚卡了一下。", "这回没跑通呀。", "它突然断了。", "这一步没成。", "好气，刚才掉链子了。", "没做成，我不装哦。", "这次算我失手嘛。"}},
		{"xiaoman", "generation_timeout", "普通任务超时。短句交代，不用客服式道歉。", []string{"刚才等太久啦。", "这一步卡超时了。", "它没按时跑完。", "这回拖得太久了。", "时间到了，还没做完。", "它今天有点不听话。"}},
	}
	for _, seed := range seeds {
		tags, _ := json.Marshal([]string{personaRuntimeScenePrefix + seed.scene})
		replies, _ := json.Marshal(seed.replies)
		id := seed.personaID + "-runtime-" + seed.scene
		if _, err := tx.Exec(`INSERT OR IGNORE INTO persona_samples (
			id, persona_id, scene_tags_json, relationship_stage, emotion, context,
			candidate_replies_json, forbidden_expressions_json, source, weight, enabled,
			created_at, updated_at
		) VALUES (?, ?, ?, '*', '自然', ?, ?,
			'["已收到您的请求","正在为您处理","任务ID","系统提示"]',
			'internal://curated/runtime-replies/2026-08-12', 30, 1, ?, ?)`,
			id, seed.personaID, string(tags), seed.context, string(replies), now, now); err != nil {
			return fmt.Errorf("seed runtime reply %s: %w", id, err)
		}
	}
	return nil
}
