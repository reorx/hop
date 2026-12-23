package text

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

func TestMain(m *testing.M) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		panic(err)
	}
	time.Local = loc
	os.Exit(m.Run())
}

var now = time.Date(2026, 12, 22, 15, 0, 0, 0, time.FixedZone("", 8*3600))

func TestWhen(t *testing.T) {
	for _, c := range []struct {
		ago  time.Duration
		want string
	}{
		{0, "今天 15:00"},
		{15 * time.Hour, "今天 00:00"},
		{15*time.Hour + time.Second, "昨天 23:59"},
		{39 * time.Hour, "昨天 00:00"},
		{39*time.Hour + time.Second, "2026-12-20 23:59"},
		{-9 * time.Hour, "明天 00:00"},
		{-33 * time.Hour, "2026-12-24 00:00"},
	} {
		if got := When(now.Add(-c.ago).UTC(), now); got != c.want {
			t.Errorf("%v ago: %s, want %s", c.ago, got, c.want)
		}
	}
}

func TestSpan(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-time.Second:                    "不到 1 分钟",
		59 * time.Second:                "不到 1 分钟",
		time.Minute:                     "1 分钟",
		59*time.Minute + 59*time.Second: "59 分钟",
		time.Hour:                       "1 小时",
		72 * time.Minute:                "1 小时 12 分",
		24 * time.Hour:                  "1 天",
		50*time.Hour + 30*time.Minute:   "2 天 2 小时",
	} {
		if got := Span(d); got != want {
			t.Errorf("%v: %s, want %s", d, got, want)
		}
	}
}

func TestState(t *testing.T) {
	at := now.Add(-time.Hour)
	later := now.Add(time.Hour)
	for _, c := range []struct {
		m           ops.Machine
		state, time string
	}{
		{ops.Machine{Machine: store.Machine{InviteExpiresAt: &later}, State: ops.StateInvited}, "等机器执行命令", "今天 14:00 生成"},
		{ops.Machine{Machine: store.Machine{InviteExpiresAt: &at}, State: ops.StateInvited}, "接入命令已过期", "今天 14:00 生成"},
		{ops.Machine{State: ops.StatePending}, "等你确认", "今天 14:00 登记"},
		{ops.Machine{State: ops.StateConnecting}, "刚连上，正在检查", "今天 14:00 起"},
		{ops.Machine{Machine: store.Machine{Mode: store.ModeDirect}, State: ops.StateConnecting}, "正在检查", "今天 14:00 起"},
		{ops.Machine{State: ops.StateOnline}, "可以登录", "今天 14:00 起"},
		{ops.Machine{State: ops.StateUnresponsive, Check: &hub.Check{}}, "登录服务没响应", "今天 14:00 起"},
		{ops.Machine{State: ops.StateUnresponsive, Check: &hub.Check{Refused: "Not allowed at this time"}}, "暂时拒绝登录", "今天 14:00 起"},
		{ops.Machine{State: ops.StateOffline}, "离线", "今天 14:00 起"},
		{ops.Machine{State: ops.StateOffline, NeverConnected: true}, "已放行，等它连上来", "今天 14:00 放行"},
		{ops.Machine{State: ops.StateRevoked}, "已吊销", "今天 14:00 吊销"},
	} {
		c.m.Since = at
		if state, since := State(c.m, now), Since(c.m, now); state != c.state || since != c.time {
			t.Errorf("%s: %s, %s", c.m.State, state, since)
		}
	}
}

// The sentences are the ones of the web prototype.
func TestEvent(t *testing.T) {
	for _, c := range []struct {
		kind, person string
		detail       map[string]any
		want         string
	}{
		{store.EventInvited, "alice", map[string]any{"user": "root"}, "alice 生成了接入命令"},
		{store.EventEnrolled, "", map[string]any{"ip": "192.0.2.1"}, "机器执行了接入命令，等你确认"},
		{store.EventEnrolled, "", map[string]any{"ip": "192.0.2.1", "user": "deploy", "startup": "service"}, "机器用 deploy 执行了接入命令，等你确认"},
		{store.EventEnrolled, "", map[string]any{"ip": "192.0.2.1", "user": "deploy", "startup": "manual", "instead_of": "root"}, "机器用 deploy 执行了接入命令，等你确认"},
		{store.EventEnrolled, "", map[string]any{"ip": "192.0.2.1", "user": "root", "startup": "cron"}, "机器执行了接入命令，等你确认"},
		{store.EventCodeMismatch, "alice", nil, "alice 填的核对码对不上，没有放行"},
		{store.EventConfirmed, "alice", nil, "alice 核对通过，允许接入"},
		{store.EventRefused, "alice", nil, "alice 拒绝了这次接入"},
		{store.EventUpdated, "alice", map[string]any{"group": "东区", "expires_at": "2027-03-31T16:00:00Z", "note": "3 楼"}, "alice 修改了资料：分组改为“东区”，到期改为 2027-03-31，备注改为“3 楼”"},
		{store.EventUpdated, "alice", map[string]any{"group": "", "expires_at": nil, "note": ""}, "alice 修改了资料：去掉了分组，到期改为一直有效，去掉了备注"},
		{store.EventUpdated, "alice", map[string]any{"address": "web-1.example.com:22", "alert_after": 43200.0}, "alice 修改了资料：地址改为 web-1.example.com，改为断开 12 小时后通知"},
		{store.EventUpdated, "alice", map[string]any{"alert_after": 0.0}, "alice 修改了资料：改为断开后不通知"},
		{store.EventUpdated, "alice", map[string]any{"alert_after": nil}, "alice 修改了资料：断开多久才通知改回默认"},
		{store.EventAdded, "alice", map[string]any{"address": "web-1.example.com:22", "user": "root"}, "alice 加入了这台机器，由 hop 直接连接 web-1.example.com"},
		{store.EventAdded, "alice", map[string]any{"address": "[2001:db8::31]:2222", "user": "root"}, "alice 加入了这台机器，由 hop 直接连接 [2001:db8::31]:2222"},
		{store.EventRevoked, "alice", nil, "alice 吊销了这台机器"},
		{store.EventExpired, "", nil, "到期，自动吊销"},
		{store.EventOnline, "", map[string]any{"ip": "192.0.2.1"}, "连上 hop，来自 192.0.2.1"},
		{store.EventOnline, "", map[string]any{"address": "web-1.example.com:22"}, "hop 连上了它"},
		{store.EventOffline, "", map[string]any{"reason": "closed"}, "断开"},
		{store.EventOffline, "", map[string]any{"reason": "revoked"}, "断开"},
		{store.EventOffline, "", map[string]any{"reason": "timeout"}, "断开，机器没有回应"},
		{store.EventOffline, "", map[string]any{"reason": "unreachable"}, "断开，hop 连不上它"},
		{store.EventOffline, "", map[string]any{"reason": "replaced"}, "断开，机器重新连了一次"},
		{store.EventOffline, "", map[string]any{"reason": "server_stop"}, "断开，hop 停止运行"},
		{store.EventSSHDDown, "", nil, "登录服务没响应"},
		{store.EventSSHDDown, "", map[string]any{"refused": "Not allowed at this time"}, "短时间内多次登录失败，机器暂时拒绝登录"},
		{store.EventSSHDUp, "", nil, "登录服务恢复"},
		{store.EventHostKeyChanged, "", map[string]any{"fingerprint": "SHA256:x"}, "主机密钥和接入时不同"},
		{store.EventHostKeyChanged, "", map[string]any{"fingerprint": "SHA256:x", "address": "web-1.example.com:22"}, "主机密钥和加入时不同"},
		{store.EventKeyReused, "", map[string]any{"ip": "192.0.2.1"}, "另一处用同一把密钥连接，已拒绝"},
		{store.EventLogin, "alice", map[string]any{"ip": "192.0.2.1"}, "alice 开始登录"},
		{store.EventLogout, "alice", map[string]any{"started_at": "2026-12-22T05:48:00.000Z"}, "alice 结束登录，用时 1 小时 12 分"},
		{store.EventLogout, "alice", map[string]any{"started_at": "2026-12-22T06:59:30.000Z"}, "alice 结束登录，用时不到 1 分钟"},
		{store.EventLogout, "alice", nil, "alice 结束登录"},
		{store.EventLogout, "bob", map[string]any{"reason": "ungranted", "started_at": "2026-12-22T06:59:30.000Z"}, "bob 结束登录，用时不到 1 分钟，因为不再允许登录"},
		{store.EventKicked, "alice", map[string]any{"count": 2.0}, "alice 断开了 2 个登录"},
		{store.EventWebLogin, "alice", map[string]any{"ip": "192.0.2.1"}, "alice 登录了网页"},
		{store.EventPersonAdded, "alice", map[string]any{"name": "bob"}, "alice 加入了 bob"},
		{store.EventPersonAdded, "", map[string]any{"name": "bob"}, "在服务器上加入了 bob"},
		{store.EventPersonAdded, "alice", map[string]any{"name": "bob", "role": "member"}, "alice 加入了成员 bob"},
		{store.EventPersonAdded, "", map[string]any{"name": "bob", "role": "admin"}, "在服务器上加入了管理员 bob"},
		{store.EventRoleChanged, "alice", map[string]any{"name": "bob", "role": "member"}, "alice 把 bob 改成了成员"},
		{store.EventRoleChanged, "alice", map[string]any{"name": "bob", "role": "admin"}, "alice 把 bob 改成了管理员"},
		{store.EventGranted, "alice", map[string]any{"name": "bob", "group": "东区"}, "alice 给 bob 开放了分组 东区"},
		{store.EventGranted, "alice", map[string]any{"name": "bob", "machine": "ctrl-1"}, "alice 给 bob 开放了这台机器"},
		{store.EventUngranted, "alice", map[string]any{"name": "bob", "group": "东区"}, "alice 不再给 bob 开放分组 东区"},
		{store.EventUngranted, "alice", map[string]any{"name": "bob", "machine": "ctrl-1"}, "alice 不再给 bob 开放这台机器"},
		{store.EventPersonKeyAdded, "alice", map[string]any{"name": "bob"}, "alice 给 bob 加了一把公钥"},
		{store.EventPersonKeyAdded, "", map[string]any{"name": "bob"}, "在服务器上给 bob 加了一把公钥"},
		{store.EventPersonRemoved, "alice", map[string]any{"name": "bob"}, "alice 移除了 bob"},
		{store.EventStarted, "", map[string]any{"version": "v1.0"}, "hop 开始运行，版本 v1.0"},
		{store.EventStopped, "", nil, "hop 停止运行"},
		{"from_the_future", "", nil, "from_the_future"},
	} {
		if got := Event(store.Event{At: now, Kind: c.kind, Person: c.person, Detail: c.detail}); got != c.want {
			t.Errorf("%s: %s, want %s", c.kind, got, c.want)
		}
	}
}

// A new kind of event must not reach people as its name in the database.
func TestEveryKindHasASentence(t *testing.T) {
	for _, kind := range []string{
		store.EventInvited, store.EventEnrolled, store.EventCodeMismatch, store.EventConfirmed, store.EventRefused, store.EventUpdated,
		store.EventRevoked, store.EventExpired, store.EventOnline, store.EventOffline, store.EventSSHDDown, store.EventSSHDUp,
		store.EventHostKeyChanged, store.EventKeyReused, store.EventLogin, store.EventLogout, store.EventKicked, store.EventWebLogin,
		store.EventPersonAdded, store.EventPersonKeyAdded, store.EventPersonRemoved, store.EventStarted, store.EventStopped,
		store.EventAdded, store.EventRoleChanged, store.EventGranted, store.EventUngranted,
	} {
		if got := Event(store.Event{Kind: kind}); strings.Contains(got, "_") || got == kind {
			t.Errorf("%s: %q", kind, got)
		}
	}
}

func TestChangesMatchTheRecordedEvent(t *testing.T) {
	group, note, at := "东区", "x", time.Date(2027, 4, 1, 0, 0, 0, 0, time.Local)
	for _, u := range []store.MachineUpdate{{}, {Group: &group}, {Group: &group, Note: &note, ExpiresAt: &at}, {ExpiresAt: new(time.Time{})},
		{Address: new("192.0.2.1:22"), AlertAfter: new(time.Hour)}, {AlertAfter: new(time.Duration(0)), Note: &note}, {AlertAfter: new(-time.Second)}} {
		detail := map[string]any{}
		if u.Group != nil {
			detail["group"] = *u.Group
		}
		if u.Note != nil {
			detail["note"] = *u.Note
		}
		if u.ExpiresAt != nil {
			detail["expires_at"] = nil
			if !u.ExpiresAt.IsZero() {
				detail["expires_at"] = u.ExpiresAt.UTC().Format(time.RFC3339)
			}
		}
		if u.Address != nil {
			detail["address"] = *u.Address
		}
		if u.AlertAfter != nil {
			detail["alert_after"] = nil
			if *u.AlertAfter >= 0 {
				detail["alert_after"] = u.AlertAfter.Seconds()
			}
		}
		if got := Event(store.Event{Kind: store.EventUpdated, Person: "a", Detail: detail}); got != "a 修改了资料："+Changes(u) {
			t.Errorf("event %q, changes %q", got, Changes(u))
		}
	}
}

func TestTable(t *testing.T) {
	rows := [][]string{{"名字", "状态", "备注"}, {"a", "可以登录", "x"}, {"vendor-a", "ok", ""}}
	got := strings.Split(Table(rows, nil), "\n")
	want := []string{
		"名字      状态      备注",
		"a         可以登录  x",
		"vendor-a  ok",
		"",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%s", strings.Join(got, "\n"))
	}
	if got := Table([][]string{{"名字", "x"}}, []int{9}); got != "名字       x\n" {
		t.Errorf("with a minimum width: %q", got)
	}
}
