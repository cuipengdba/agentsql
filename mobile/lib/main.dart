import 'package:material_ui/material_ui.dart';
import 'package:mobile_scanner/mobile_scanner.dart';

import 'workspace.dart';
import 'managed.dart';
import 'monitor.dart';
import 'brief.dart';
import 'result_view.dart';
import 'review_desk.dart';

const ink = Color(0xff102d44);
const teal = Color(0xff007b72);
const muted = Color(0xff4d6777);
const canvas = Color(0xfff1f6f7);
const lead = TextStyle(
  fontSize: 24,
  fontWeight: FontWeight.w700,
  letterSpacing: -.5,
  color: ink,
);
const note = TextStyle(color: muted, height: 1.6);
const gap = SizedBox(height: 16);
void main() => runApp(ManagedLaunch((p) => AgentSQL(policy: p)));

class AgentSQL extends StatelessWidget {
  const AgentSQL({super.key, this.policy});
  final ClientPolicy? policy;
  @override
  Widget build(BuildContext context) {
    final shape = RoundedRectangleBorder(
      borderRadius: BorderRadius.circular(15),
    );
    return MaterialApp(
      title: 'AgentSQL',
      debugShowCheckedModeBanner: false,
      theme: ThemeData(
        useMaterial3: true,
        scaffoldBackgroundColor: canvas,
        colorScheme: ColorScheme.fromSeed(seedColor: teal)
            .copyWith(primary: teal, surface: Colors.white),
        inputDecorationTheme: InputDecorationTheme(
          filled: true,
          fillColor: Colors.white,
          border: OutlineInputBorder(
            borderRadius: BorderRadius.circular(14),
            borderSide: const BorderSide(color: Color(0xffd8e4e8)),
          ),
        ),
        filledButtonTheme: FilledButtonThemeData(
          style: FilledButton.styleFrom(
            minimumSize: const Size(0, 52),
            shape: shape,
          ),
        ),
        outlinedButtonTheme: OutlinedButtonThemeData(
          style: OutlinedButton.styleFrom(
            minimumSize: const Size(0, 52),
            shape: shape,
          ),
        ),
      ),
      home: Desk(policy: policy),
    );
  }
}

class Desk extends StatefulWidget {
  const Desk({super.key, this.exchange = sendJson, this.policy});
  final ClientPolicy? policy;
  final Exchange exchange;
  @override
  State<Desk> createState() => _DeskState();
}

class _DeskState extends State<Desk> with WidgetsBindingObserver {
  final address = TextEditingController(),
      account = TextEditingController(),
      password = TextEditingController(),
      question = TextEditingController();
  Workspace? workspace;
  Answer? answer;
  List<Conversation> recent = [];
  Conversation? resume;
  List<PublishedMetric> metrics = [];
  PublishedMetric? selectedMetric;
  void clearMetrics() {
    metrics = [];
    selectedMetric = null;
  }

  ScreenDraft? draft;
  void forgetConversation() {
    draft = null;
    clearMetrics();
    recent = [];
    resume = null;
  }

  List<ScreenRef>? boards;
  PersonalScreen? screen;
  final invite = TextEditingController();
  void closeScreens() {
    invite.clear();
    screen = null;
    boards = null;
  }

  Source? selected;
  List<Source> sources = [];
  String version = '', error = '', asked = '', access = '';
  bool busy = false, hidden = false, useOIDC = false;
  int epoch = 0;
  @override
  void initState() {
    super.initState();
    address.text = widget.policy?.ask ?? "";
    WidgetsBinding.instance.addObserver(this);
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    epoch++;
    workspace?.logout();
    for (final c in [address, account, password, question, invite]) {
      c.dispose();
    }
    super.dispose();
  }

  void reset({String message = ''}) {
    closeScreens();
    epoch++;
    workspace?.logout();
    workspace = null;
    answer = null;
    selected = null;
    forgetConversation();
    sources = [];
    access = '';
    account.clear();
    password.clear();
    question.clear();
    asked = '';
    busy = false;
    error = message;
    version = '';
    useOIDC = false;
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (!mounted) return;
    setState(() {
      hidden = state != AppLifecycleState.resumed;
      if (hidden) {
        closeScreens();
        forgetConversation();
        answer = null;
        asked = '';
        if ((busy && workspace != null) ||
            state == AppLifecycleState.paused ||
            state == AppLifecycleState.detached) {
          reset(message: workspace != null ? '为保护企业数据，返回后请重新连接。' : '');
        }
      }
    });
  }

  Future<void> run(Future<void Function()> Function() task) async {
    if (busy || hidden) return;
    FocusManager.instance.primaryFocus?.unfocus();
    final generation = ++epoch;
    setState(() {
      busy = true;
      error = '';
      access = '';
      answer = null;
      asked = '';
    });
    bool active() => mounted && generation == epoch;
    try {
      final apply = await task();
      if (active() && !hidden) setState(apply);
    } on Problem catch (e) {
      if (active())
        setState(() {
          if (e.expired) {
            reset(message: e.message);
          } else {
            error = e.message;
          }
        });
    } catch (_) {
      if (active()) setState(() => error = '无法完成请求，请联系管理员检查服务和版本。');
    } finally {
      if (active()) setState(() => busy = false);
    }
  }

  Future<void> scan() async {
    final raw = await Navigator.of(context)
        .push<String>(MaterialPageRoute(builder: (_) => const Scan()));
    if (raw == null || !mounted) return;
    setState(() {
      try {
        address.text = enterpriseAddress(raw).toString();
        error = '';
      } on Problem catch (e) {
        address.clear();
        error = e.message;
      }
    });
  }

  Widget banner(String heading, String text, IconData icon) => Container(
    padding: const EdgeInsets.all(20),
    decoration: BoxDecoration(
      borderRadius: BorderRadius.circular(22),
      gradient: const LinearGradient(
        colors: [Color(0xff0c263e), Color(0xff114754)],
        end: Alignment.bottomRight,
      ),
    ),
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Icon(icon, color: const Color(0xff74ead6), size: 30),
        gap,
        Text(heading, style: lead.copyWith(color: Colors.white)),
        const SizedBox(height: 7),
        Text(
          text,
          style: const TextStyle(height: 1.6, color: Color(0xffd0e6ed)),
        ),
      ],
    ),
  );

  List<Widget> connect() => [
    banner('连接企业工作台', '使用管理员提供的问数地址。内网部署请先连接企业网络或 VPN。', Icons.hub_outlined),
    gap,
    gap,
    TextField(
      key: const Key('address'),
      controller: address,
      enabled: !busy && widget.policy == null,
      autocorrect: false,
      keyboardType: TextInputType.url,
      enableSuggestions: false,
      decoration: const InputDecoration(
        labelText: '企业 HTTPS 地址',
        hintText: 'https://ask.example.com',
        prefixIcon: Icon(Icons.language),
      ),
    ),
    gap,
    FilledButton(
      onPressed: busy
          ? null
          : () => run(() async {
              final instance = Workspace(
                address.text,
                exchange: widget.exchange,
              );
              final result = await instance.inspect();
              return () {
                workspace = instance;
                version = result;
              };
            }),
      child: const Text('检查连接'),
    ),
    const SizedBox(height: 10),
    if (widget.policy != null)
      Text('企业受管 · 批次 ${widget.policy!.ring} · 构建 $clientBuild', style: note)
    else
      OutlinedButton.icon(
        onPressed: busy ? null : scan,
        icon: const Icon(Icons.qr_code_scanner),
        label: const Text('扫描企业地址二维码'),
      ),
    gap,
    const Text('首次接入请向管理员核对完整域名。请勿输入数据库连接串、密码或模型密钥。', style: note),
    gap,
    const Divider(),
    if (widget.policy == null || widget.policy!.gateway.isNotEmpty)
      TextButton.icon(
        icon: const Icon(Icons.shield_outlined),
        label: const Text('独立登录安全网关'),
        onPressed: busy
            ? null
            : () => Navigator.of(context).push(
                MaterialPageRoute<void>(
                  builder: (_) => ReviewDesk(fixed: widget.policy?.gateway),
                ),
              ),
      ),
  ];

  List<Widget> login(Workspace current) => [
    banner(
      '确认企业地址',
      '${current.base}\n${version.isEmpty ? 'AgentSQL 问数' : 'AgentSQL 问数 · $version'}',
      Icons.verified_user_outlined,
    ),
    gap,
    const Text('请与管理员核对上方地址后再输入问数账号。请使用匹配的服务端和客户端。', style: note),
    if (current.oidcAvailable) ...[
      SwitchListTile(
        contentPadding: EdgeInsets.zero,
        title: const Text('企业单点登录'),
        value: useOIDC,
        onChanged: busy
            ? null
            : (value) => setState(() {
                password.clear();
                useOIDC = value;
              }),
      ),
      if (useOIDC)
        const Text(
          '在浏览器打开管理员提供的企业问数登录页。完成认证后，将两分钟内有效的登录码粘贴在下方。不要转发登录码。',
          style: note,
        ),
    ],
    gap,
    TextField(
      key: const Key('account'),
      controller: account,
      enabled: !busy,
      decoration: const InputDecoration(
        labelText: '问数账号',
        prefixIcon: Icon(Icons.person_outline),
      ),
    ),
    gap,
    TextField(
      key: const Key('password'),
      controller: password,
      enabled: !busy,
      obscureText: true,
      autocorrect: false,
      enableSuggestions: false,
      decoration: InputDecoration(
        labelText: useOIDC ? '一次性登录码' : '密码',
        prefixIcon: const Icon(Icons.lock_outline),
      ),
    ),
    gap,
    FilledButton(
      onPressed: busy
          ? null
          : () => run(() async {
              if (account.text.trim().isEmpty || password.text.isEmpty)
                throw Problem(useOIDC ? '请输入问数账号和一次性登录码。' : '请输入问数账号和密码。');
              final pending = current.login(
                account.text,
                password.text,
                oidc: useOIDC,
              );
              password.clear();
              final items = await pending;
              return () {
                sources = items;
                selected = items.isEmpty ? null : items.first;
              };
            }),
      child: const Text('确认地址并登录'),
    ),
    TextButton(
      onPressed: busy ? null : () => setState(() => reset()),
      child: const Text('更换地址'),
    ),
  ];

  Future<void> openBoard(Workspace current, ScreenRef item) => run(() async {
    screen = null;
    final result = await current.openScreen(item);
    return () {
      screen = result;
    };
  });

  List<Widget> personal(Workspace current, List<ScreenRef> items) => [
    Align(
      alignment: Alignment.centerLeft,
      child: TextButton.icon(
        onPressed: busy
            ? null
            : () => setState(() {
                closeScreens();
                error = '';
              }),
        icon: const Icon(Icons.arrow_back),
        label: const Text('返回问数'),
      ),
    ),
    if (screen case final value?) ...[
      Text(value.ref.name, style: lead),
      Text(
        '${value.ref.shared ? '共享看板 · 按我的权限' : '个人大屏'} · 修订 ${value.revision} · ${value.cards.length} 张卡片',
        style: note,
      ),
      OutlinedButton.icon(
        onPressed: busy ? null : () => openBoard(current, value.ref),
        icon: const Icon(Icons.refresh),
        label: const Text('按当前权限刷新全部卡片'),
      ),
      for (final (index, card) in value.cards.indexed) ...[
        gap,
        ResultView(
          card.answer,
          key: ObjectKey(card.answer),
          title: card.title.isEmpty ? '卡片 ${index + 1}' : card.title,
        ),
      ],
    ] else ...[
      Text('我的 BI 大屏', style: lead),
      if (items.isEmpty)
        const Text('选择已有对话中的结果生成大屏，或在网页保存 1 至 6 张数据卡片的个人大屏。', style: note)
      else
        const Text('每次打开或刷新都会重新核验权限、查询全部卡片并记录审计。', style: note),
      if (busy) const Text('正在核验，请稍候…'),
      for (final ref in items)
        OutlinedButton(
          onPressed: busy ? null : () => openBoard(current, ref),
          child: Text(ref.name),
        ),
      gap,
      const Divider(),
      Text('同事分享的看板', style: lead),
      const Text('请先让同事在网页仪表板中邀请你。链接只用于定位看板，数据按你的权限重新查询。', style: note),
      gap,
      TextField(
        controller: invite,
        enabled: !busy,
        autocorrect: false,
        enableSuggestions: false,
        keyboardType: TextInputType.url,
        decoration: const InputDecoration(labelText: '粘贴看板分享链接'),
      ),
      FilledButton.icon(
        icon: const Icon(Icons.people_outline),
        label: const Text('查看共享看板'),
        onPressed: busy
            ? null
            : () => run(() async {
                final link = invite.text;
                invite.clear();
                final result = await current.openShared(link);
                return () {
                  screen = result;
                };
              }),
      ),
    ],
  ];

  List<Widget> editor(Workspace current, ScreenDraft d) => [
    Text('生成个人大屏', style: lead),
    const Text('从同一对话选择 1 至 6 个已审计的完整结果。仅保存标题、顺序和引用，每次查看重新查询。', style: note),
    gap,
    TextFormField(
      key: ObjectKey(d),
      initialValue: d.name,
      enabled: !busy,
      maxLength: 120,
      decoration: const InputDecoration(labelText: '大屏名称'),
      onChanged: (v) => setState(() => d.name = v),
    ),
    for (final (i, card) in d.selected.indexed)
      Column(
        key: ObjectKey(card),
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text('${i + 1} · 审计 #${card.audit}', style: note),
              ),
              IconButton(
                tooltip: '上移',
                onPressed: busy || i == 0
                    ? null
                    : () => setState(() => d.move(i, -1)),
                icon: const Icon(Icons.arrow_upward),
              ),
              IconButton(
                tooltip: '下移',
                onPressed: busy || i + 1 == d.selected.length
                    ? null
                    : () => setState(() => d.move(i, 1)),
                icon: const Icon(Icons.arrow_downward),
              ),
              IconButton(
                tooltip: '移出大屏',
                onPressed: busy ? null : () => setState(() => d.toggle(card)),
                icon: const Icon(Icons.remove_circle_outline),
              ),
            ],
          ),
          TextFormField(
            initialValue: card.title,
            enabled: !busy,
            maxLength: 120,
            decoration: const InputDecoration(labelText: '卡片标题'),
            onChanged: (s) => setState(() => card.title = s),
          ),
        ],
      ),
    FilledButton(
      onPressed: busy || !d.valid
          ? null
          : () => run(() async {
              final name = await current.saveScreen(d);
              return () {
                forgetConversation();
                access = '已保存「$name」。可在我的 BI 大屏或电脑端仪表板查看。';
              };
            }),
      child: Text('保存个人大屏（${d.selected.length}/6）'),
    ),
    TextButton(
      onPressed: busy
          ? null
          : () => setState(() {
              draft = null;
              error = '';
            }),
      child: const Text('返回对话'),
    ),
    const Text('保存遇到冲突请先返回核对大屏列表，再刷新对话。', style: note),
    gap,
    for (final item in d.options)
      CheckboxListTile(
        value: d.selected.contains(item),
        title: Text(item.question),
        subtitle: Text('审计 #${item.audit}'),
        onChanged:
            busy || (d.selected.length >= 6 && !d.selected.contains(item))
            ? null
            : (_) => setState(() => d.toggle(item)),
      ),
  ];

  List<Widget> query(Workspace current) => [
    Text('向数据提问', style: lead),
    const SizedBox(height: 4),
    Text(current.base.host, style: note),
    Text('Android 会话 ${current.sessionLabel} · 可在网页版挂失', style: note),
    gap,
    if (!current.hasPending)
      OutlinedButton.icon(
        onPressed: busy
            ? null
            : () => run(() async {
                forgetConversation();
                final refs = await current.screens();
                return () {
                  boards = refs;
                };
              }),
        icon: const Icon(Icons.dashboard_outlined),
        label: const Text('我的 BI 大屏'),
      ),
    if (sources.isEmpty)
      banner('暂无可用数据源', '请让管理员检查个人绑定和数据源授权。配置完成后重新登录。', Icons.storage_rounded)
    else ...[
      DropdownButtonFormField<Source>(
        initialValue: selected,
        isExpanded: true,
        decoration: const InputDecoration(
          labelText: '已授权数据源',
          prefixIcon: Icon(Icons.storage_rounded),
        ),
        items: sources
            .map(
              (s) => DropdownMenuItem(
                value: s,
                child: Text(s.name, overflow: TextOverflow.ellipsis),
              ),
            )
            .toList(),
        onChanged: busy || current.hasPending
            ? null
            : (s) => setState(() {
                selected = s;
                forgetConversation();
                access = '';
                answer = null;
                asked = '';
                error = '';
                question.clear();
              }),
      ),
      Align(
        alignment: Alignment.centerLeft,
        child: TextButton.icon(
          onPressed: busy || selected == null
              ? null
              : () => run(() async {
                  final status = await current.checkAccess(selected!);
                  return () {
                    access = status;
                  };
                }),
          icon: const Icon(Icons.verified_user_outlined),
          label: const Text('检查访问权限'),
        ),
      ),
      if (access.isNotEmpty)
        Semantics(liveRegion: true, child: Text(access, style: note)),
      gap,
      if (!current.hasPending) ...[
        Align(
          alignment: Alignment.centerLeft,
          child: TextButton.icon(
            onPressed: busy || selected == null
                ? null
                : () => run(() async {
                    forgetConversation();
                    final items = await current.recent(selected!);
                    return () {
                      recent = items;
                      access = items.isEmpty
                          ? '当前数据源暂无可继续的对话。'
                          : '只显示当前账号最近 20 条普通对话，选择后发送问题才会查询。';
                    };
                  }),
            icon: const Icon(Icons.history_rounded),
            label: const Text('继续已有对话'),
          ),
        ),
        if (recent.isNotEmpty) ...[
          DropdownButtonFormField<Conversation>(
            key: ObjectKey(recent),
            initialValue: resume,
            isExpanded: true,
            decoration: const InputDecoration(labelText: '当前对话'),
            hint: const Text('新对话'),
            items: recent
                .map(
                  (c) => DropdownMenuItem(
                    value: c,
                    child: Text(
                      '${c.updated.toLocal().toString().substring(0, 16)} · ${c.title}',
                      overflow: TextOverflow.ellipsis,
                    ),
                  ),
                )
                .toList(),
            onChanged: busy
                ? null
                : (c) => setState(() {
                    clearMetrics();
                    resume = c;
                    answer = null;
                    asked = '';
                    question.clear();
                    error = '';
                  }),
          ),
          if (resume case final chat?)
            OutlinedButton.icon(
              icon: const Icon(Icons.dashboard_outlined),
              label: const Text('从此对话生成大屏'),
              onPressed: busy
                  ? null
                  : () => run(() async {
                      final loaded = await current.compose(chat);
                      return () {
                        draft = loaded;
                      };
                    }),
            ),
          TextButton(
            onPressed: busy
                ? null
                : () => setState(() {
                    forgetConversation();
                    answer = null;
                    asked = '';
                    question.clear();
                    access = '';
                  }),
            child: const Text('切换到新对话'),
          ),
          gap,
        ],
      ],
      if (current.hasPending) ...[
        banner(
          '确认查询状态',
          '请先检查回执，避免重复查询。检查状态不会运行 SQL。',
          Icons.receipt_long_outlined,
        ),
        OutlinedButton(
          onPressed: busy
              ? null
              : () => run(() async {
                  final status = await current.checkReceipt();
                  return () {
                    access = status;
                    if (!current.hasPending) question.clear();
                  };
                }),
          child: const Text('检查处理状态'),
        ),
        if (current.canRetry)
          FilledButton(
            onPressed: busy
                ? null
                : () => run(() async {
                    final label = current.pendingLabel;
                    final result = await current.retry();
                    return () {
                      access = '原请求重试成功。';
                      asked = label;
                      answer = result;
                      question.clear();
                    };
                  }),
            child: const Text('用原请求重试'),
          ),
        TextButton(
          onPressed: busy
              ? null
              : () => setState(() {
                  current.dismissReceipt();
                  access = '已关闭本机回执，服务器任务可能仍在执行。';
                  question.clear();
                  error = '';
                }),
          child: const Text('关闭回执，不重发'),
        ),
      ] else if (metrics.isNotEmpty) ...[
        DropdownButtonFormField<PublishedMetric>(
          key: ObjectKey(metrics),
          initialValue: selectedMetric,
          decoration: const InputDecoration(labelText: '已发布指标'),
          isExpanded: true,
          items: metrics
              .map(
                (m) => DropdownMenuItem(
                  value: m,
                  child: Text(
                    '${m.name} · v${m.version}',
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
              )
              .toList(),
          onChanged: busy ? null : (m) => setState(() => selectedMetric = m),
        ),
        gap,
        if (selectedMetric case final m?) ...[
          Text(m.name, style: lead),
          Text(
            '口径 · ${m.aggregation} · ${m.annual ? '按年度分组' : '全部授权时间'}',
            style: note,
          ),
          OutlinedButton(
            onPressed: busy
                ? null
                : () => run(() async {
                    final (result, chat) = await current.morning(selected!, m);
                    final now = DateTime.now();
                    final summary = summarizeMetric(result, m.annual, now.year);
                    return () {
                      forgetConversation();
                      recent = [chat];
                      resume = chat;
                      asked =
                          '经营晨报 · ${now.year}年${now.month}月${now.day}日\n${m.label} · ${m.aggregation}\n$summary';
                      answer = result;
                      question.clear();
                      access = '已在独立对话中生成，输入问题可继续追问。';
                    };
                  }),
            child: const Text('生成单项经营晨报并开启追问'),
          ),
          OutlinedButton.icon(
            icon: const Icon(Icons.notifications_outlined),
            onPressed: busy
                ? null
                : () async {
                    final monitorSource = selected!;
                    setState(() {
                      answer = null;
                      asked = '';
                    });
                    await Navigator.of(context).push<void>(
                      MaterialPageRoute(
                        builder: (_) => Monitor(current, monitorSource, m),
                      ),
                    );
                    if (mounted) setState(clearMetrics);
                  },
            label: const Text('前台订阅与阈值'),
          ),
          Text('口径 v${m.version}  ·  编号 ${m.id}', style: note),
          Text(
            '时间范围为全部授权时间。按已发布口径计算，不附加日期筛选。当前数据源为${selected!.name}。',
            style: note,
          ),
          gap,
          FilledButton(
            onPressed: busy
                ? null
                : () => run(() async {
                    clearMetrics();
                    final result = await current.ask(
                      selected!,
                      m.label,
                      resume: resume,
                      metric: m,
                    );
                    return () {
                      asked = m.label;
                      answer = result;
                      question.clear();
                    };
                  }),
            child: const Text('确认口径和范围并查询'),
          ),
        ],
        TextButton(
          onPressed: busy ? null : () => setState(clearMetrics),
          child: const Text('取消，返回提问'),
        ),
      ] else ...[
        OutlinedButton.icon(
          onPressed: busy || selected == null
              ? null
              : () => run(() async {
                  final items = await current.metrics(selected!);
                  return () {
                    metrics = items;
                    selectedMetric = items.isEmpty ? null : items.first;
                    if (items.isEmpty) access = '当前数据源暂无可用的已发布指标。';
                  };
                }),
          icon: const Icon(Icons.analytics_outlined),
          label: const Text('选择已发布指标'),
        ),
        TextField(
          key: const Key('question'),
          controller: question,
          enabled: !busy,
          minLines: 2,
          maxLines: 4,
          maxLength: 2000,
          enableSuggestions: false,
          autocorrect: false,
          decoration: const InputDecoration(
            labelText: '你的问题',
            hintText: '例如，本月已支付订单有多少笔？',
          ),
        ),
        FilledButton.icon(
          onPressed: busy
              ? null
              : () => run(() async {
                  access = '';
                  final value = question.text.trim();
                  final result = await current.ask(
                    selected!,
                    value,
                    resume: resume,
                  );
                  return () {
                    asked = value;
                    answer = result;
                    question.clear();
                  };
                }),
          icon: const Icon(Icons.arrow_upward_rounded),
          label: Text(busy ? '正在核验并查询…' : '发送问题'),
        ),
      ],
      if (answer != null) ...[gap, resultPanel(answer!)],
    ],
  ];

  Widget resultPanel(Answer a) =>
      ResultView(a, title: asked, key: ObjectKey(a));

  @override
  Widget build(BuildContext context) {
    final current = workspace;
    if (hidden) return const ColoredBox(color: ink);
    return Scaffold(
      body: SafeArea(
        child: Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 600),
            child: ListView(
              padding: const EdgeInsets.fromLTRB(22, 12, 22, 24),
              children: [
                Row(
                  children: [
                    const Icon(Icons.shield_outlined, color: teal, size: 26),
                    const SizedBox(width: 7),
                    const Expanded(
                      child: Text(
                        'AgentSQL',
                        style: TextStyle(
                          fontSize: 20,
                          color: ink,
                          fontWeight: FontWeight.w800,
                        ),
                      ),
                    ),
                    if (current?.signedIn == true) ...[
                      IconButton(
                        tooltip: '锁定并清除本地会话',
                        icon: const Icon(Icons.lock_outline),
                        onPressed: () =>
                            setState(() => reset(message: '已锁定，请重新登录。')),
                      ),
                      TextButton(
                        onPressed: () => setState(() => reset()),
                        child: const Text('退出登录'),
                      ),
                    ] else
                      const Text('移动问数', style: note),
                  ],
                ),
                gap,
                if (current == null)
                  ...connect()
                else if (!current.signedIn)
                  ...login(current)
                else if (draft case final d?)
                  ...editor(current, d)
                else if (boards case final items?)
                  ...personal(current, items)
                else
                  ...query(current),
                if (busy) ...[gap, const LinearProgressIndicator()],
                if (error.isNotEmpty) ...[
                  gap,
                  Semantics(
                    liveRegion: true,
                    child: Text(
                      error,
                      style: TextStyle(
                        color: Theme.of(context).colorScheme.error,
                        height: 1.6,
                      ),
                    ),
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class Scan extends StatefulWidget {
  const Scan({super.key});
  @override
  State<Scan> createState() => _ScanState();
}

class _ScanState extends State<Scan> {
  bool done = false;
  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(title: const Text('扫描企业地址')),
    body: MobileScanner(
      onDetect: (capture) {
        if (done || !mounted) return;
        for (final code in capture.barcodes) {
          final value = code.rawValue;
          if (code.format == BarcodeFormat.qrCode && value != null) {
            done = true;
            Navigator.of(context).pop(value);
            return;
          }
        }
      },
      errorBuilder: (context, error) =>
          const Center(child: Text('相机不可用，请返回并手动填写企业地址。')),
    ),
  );
}
