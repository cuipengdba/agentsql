import { loginIssue, workspaceIssue, readSession, saveSession, preference } from './login-session.js';
import { tokenLimitValid, modelAddressValid, modelIssue, modelSupplierRules, discoveryIssue, isModelRequest } from './model-form.js';
import { resultChartPanel } from './chart.js';
import { screenSource } from './bi-screen.js';
import { setupScreenLinks } from './screen-links.js';
import { setupScreenPublication } from './screen-publication.js';
import { setupDashboard } from './dashboard.js';
import { setupAssistants } from './assistants.js';
import { setupChatSettings } from './chat-settings.js';
import { addDirectoryReview } from './directory-review.js';
import { setupUserVariableEditor } from './user-variables.js';
import { setupSupportDesk } from './support-desk.js';
import { setupFirstQuery, sheetCheck, importReceipt } from './first-query.js';
import { setupPreflight } from './preflight.js';
import { setupFileWorkspace } from './file-setup.js';
import { renderSourceRelations } from './source-relations.js';
import { recordID, setupExecutionDetails } from './execution.js';
import { setupKeyMetrics } from './key-metrics.js';
import { setupKnowledge } from './knowledge.js';
import { setupEnterpriseAccess } from './enterprise-access.js';
import { setupDataPermissions } from './data-permissions.js';
import { addMetricReviewLabels } from './metric-review.js';
import { setupManagedMetrics } from './managed-metrics.js';
import { questionReview, metricCalendar, renderBasis, compareBasis } from './answer-basis.js';
import { addMetricIntentLabels, setupMetricIntent } from './metric-intent.js';

const apiRoot = new URL('../api/v1', import.meta.url).pathname;
const $ = id => document.getElementById(id);
const copy = {
  'zh-CN': {menu:'菜单',loginTitle:'与数据对话',loginSubtitle:'使用你的账号登录 AgentSQL',account:'账号',password:'密码',login:'登录',qa:'问数',newChat:'＋ 新建对话',history:'最近对话',logout:'退出',protected:'受控数据访问',theme:'切换主题',title:'让每个问题，都有数据依据。',subtitle:'选择数据源，用自然语言探索业务数据。',feature1:'按权限查询',feature2:'敏感信息脱敏',feature3:'全程可追溯',datasource:'数据源',question:'你的问题',placeholder:'例如：按地区汇总销售额',review:'请结合 SQL 与结果核实模型回答。',cancel:'停止',send:'发送 ↗',refreshNotice:'历史结果会按当前权限重新读取。',working:'正在生成并验证查询…',reading:'正在读取结果…',empty:'没有可用的数据源，请联系管理员配置访问权限。',failed:'请求未完成，请检查权限或稍后重试。',cancelled:'已停止请求。',sql:'查看 SQL',rows:'行',audit:'审计记录',noRows:'查询成功，没有匹配的数据。',unfinished:'请求尚未完成。',loginFailed:'登录失败，请检查账号和密码。'},
  en: {menu:'Menu',loginTitle:'Talk to your data',loginSubtitle:'Sign in to AgentSQL with your account',account:'Account',password:'Password',login:'Sign in',qa:'Q&A',newChat:'+ New conversation',history:'Recent conversations',logout:'Sign out',protected:'Controlled data access',theme:'Toggle theme',title:'Give every question a data-backed answer.',subtitle:'Choose a datasource and explore your business data in natural language.',feature1:'Permission-aware queries',feature2:'Sensitive data masking',feature3:'Traceable results',datasource:'Datasource',question:'Your question',placeholder:'For example: summarize sales by region',review:'Review the SQL and results to verify model answers.',cancel:'Stop',send:'Send ↗',refreshNotice:'Historical results are refreshed under current permissions.',working:'Generating and checking your query…',reading:'Loading results…',empty:'No datasources are available. Ask your administrator to configure access.',failed:'The request did not complete. Check permissions or try again later.',cancelled:'Request stopped.',sql:'View SQL',rows:'rows',audit:'Audit record',noRows:'The query succeeded with no matching rows.',unfinished:'This request has not completed.',loginFailed:'Sign-in failed. Check your account and password.'}
};
Object.assign(copy['zh-CN'], {chartDimension:'维度',chartMeasures:'指标（最多4个）',chartHorizontal:'条形图',chartCurrentOnly:'仅显示当前受权结果前20行；选择仅在当前视图生效，重开使用问题指定的默认图表',chartInvalid:'当前选择无法安全绘图。请选择不同的维度与1–4个数值指标；饼图仅支持单个非负指标。已显示原始表格。',chartTruncated:'网关返回的结果已截断'});
Object.assign(copy.en, {chartDimension:'Dimension',chartMeasures:'Measures (up to 4)',chartHorizontal:'Horizontal bars',chartCurrentOnly:'First 20 currently authorized rows. Choices apply to this view only; reopening uses the question’s default chart.',chartInvalid:'This selection cannot be plotted safely. Choose a distinct dimension and 1–4 numeric measures; pies require one nonnegative measure. The raw table is shown.',chartTruncated:'Gateway result is truncated'});
Object.assign(copy['zh-CN'], {
  semanticNav:'业务语义',semanticTitle:'业务语义',semanticIntro:'术语和 SQL 示例只作为已授权问数的参考，不会绕过当前数据库权限。',semanticAdd:'新增',terms:'术语',examples:'SQL 示例',search:'搜索',termWord:'术语',description:'说明',aliases:'别名（逗号分隔）',termSources:'限定数据源（可不选）',exampleQuestion:'示例问题',exampleSQL:'示例 SQL',exampleSource:'数据源',enabled:'启用',disabled:'已停用',save:'保存',formCancel:'取消',previous:'上一页',next:'下一页',edit:'编辑',remove:'删除',disable:'停用',enable:'启用',noSemantic:'暂无记录',semanticSaved:'已保存',semanticDeleted:'已删除',confirmDelete:'确定删除这条记录？',items:'条',newTerm:'新增术语',editTerm:'编辑术语',newExample:'新增 SQL 示例',editExample:'编辑 SQL 示例',sourceRequired:'请先配置有权限的数据源。'
});
Object.assign(copy['zh-CN'], {sourceNav:'数据源',sourceTitle:'数据源',sourceIntro:'查看当前有权访问的数据源、表和字段。预览仍通过受控网关执行。',sourceEmpty:'没有可用的数据源',tableEmpty:'当前没有可见表',fieldEmpty:'当前没有可见字段',previewEmpty:'预览没有返回数据',previewTitle:'预览（最多 100 行）',sourceLoading:'正在读取当前权限下的元数据…'});
Object.assign(copy.en, {
  semanticNav:'Business semantics',semanticTitle:'Business semantics',semanticIntro:'Terms and SQL examples provide context for authorized Q&A; they never bypass current database permissions.',semanticAdd:'Add',terms:'Terms',examples:'SQL examples',search:'Search',termWord:'Term',description:'Description',aliases:'Aliases (comma separated)',termSources:'Limit to datasources (optional)',exampleQuestion:'Example question',exampleSQL:'Example SQL',exampleSource:'Datasource',enabled:'Enabled',disabled:'Disabled',save:'Save',formCancel:'Cancel',previous:'Previous',next:'Next',edit:'Edit',remove:'Delete',disable:'Disable',enable:'Enable',noSemantic:'No records yet',semanticSaved:'Saved',semanticDeleted:'Deleted',confirmDelete:'Delete this record?',items:'items',newTerm:'Add term',editTerm:'Edit term',newExample:'Add SQL example',editExample:'Edit SQL example',sourceRequired:'Configure an authorized datasource first.'
});
Object.assign(copy.en, {sourceNav:'Datasources',sourceTitle:'Datasources',sourceIntro:'Explore your currently authorized datasources, tables, and fields. Previews still run through the controlled gateway.',sourceEmpty:'No datasources are available',tableEmpty:'No visible tables',fieldEmpty:'No visible fields',previewEmpty:'No rows returned for this preview',previewTitle:'Preview (up to 100 rows)',sourceLoading:'Loading metadata under current permissions…'});
Object.assign(copy['zh-CN'], {suggestions:'推荐问题',positioning:'首次使用？选择个人 Excel、托管 Excel 或已授权的业务库，再点「首次问数」查看示例。',renameChat:'重命名',deleteChat:'删除',renamePrompt:'对话名称（最多 64 个字）',deletePrompt:'确定删除这个对话？',invalidChatName:'对话名称须为 1–64 个字。',searchChats:'搜索对话',noMatchingChats:'没有匹配的对话'});
Object.assign(copy.en, {suggestions:'Suggested questions',positioning:'New here? Use First query to explore personal Excel files, managed Excel files or an authorized business database.',renameChat:'Rename',deleteChat:'Delete',renamePrompt:'Conversation name (up to 64 characters)',deletePrompt:'Delete this conversation?',invalidChatName:'The conversation name must be 1–64 characters.',searchChats:'Search conversations',noMatchingChats:'No matching conversations'});
Object.assign(copy['zh-CN'], {chartTable:'表格',chartBar:'柱状图',chartLine:'折线图',chartPie:'饼图'});
Object.assign(copy.en, {chartTable:'Table',chartBar:'Bar',chartLine:'Line',chartPie:'Pie'});
Object.assign(copy['zh-CN'], {dashboardNav:'仪表板',dashboardTitle:'仪表板',dashboardIntro:'保存画布配置。每次打开都按当前权限重新查询并审计。',dashboardNew:'新建仪表板',dashboardName:'名称',dashboardAddText:'添加文字',dashboardAddChart:'添加当前对话结果',dashboardCardTitle:'卡片标题',dashboardText:'文字',dashboardChart:'图表',dashboardPending:'保存后按当前权限加载结果。',dashboardNoChart:'这份结果不能生成所选图表。',dashboardEmpty:'暂无仪表板',dashboardSaving:'正在保存…',dashboardSaved:'已保存，并重新按当前权限读取。',dashboardDeleted:'仪表板已删除。',dashboardConfirmDelete:'确定删除这个仪表板？'});
Object.assign(copy.en, {dashboardNav:'Dashboards',dashboardTitle:'Dashboards',dashboardIntro:'Save canvas configuration. Opening a dashboard reruns every query under current permissions with an audit.',dashboardNew:'New dashboard',dashboardName:'Name',dashboardAddText:'Add text',dashboardAddChart:'Add current conversation result',dashboardCardTitle:'Card title',dashboardText:'Text',dashboardChart:'Chart',dashboardPending:'Save to load this result under current permissions.',dashboardNoChart:'This result cannot produce the selected chart.',dashboardEmpty:'No dashboards yet',dashboardSaving:'Saving…',dashboardSaved:'Saved and refreshed under current permissions.',dashboardDeleted:'Dashboard deleted.',dashboardConfirmDelete:'Delete this dashboard?'});
Object.assign(copy['zh-CN'], {analyze:'分析结果',predict:'趋势判断',narrativeScope:'分析行数',narrativeMethod:'方法：基于当前授权样本的模型回答',narrativeExactMethod:'方法：按当前授权结果计算',narrativeCaution:'模型回答可能有误，请结合 SQL 和数据核实；数值趋势只是线性外推示意。',narrativeStale:'当前数据或权限已变化，历史分析不再显示。',forecastUnavailable:'当前结果不是至少三行的有序时间或数值序列，只提供文字判断。',forecastMethod:'线性趋势示意'});
Object.assign(copy.en, {analyze:'Analyze result',predict:'Trend outlook',narrativeScope:'Analyzed rows',narrativeMethod:'Method: model answer from a currently authorized sample',narrativeExactMethod:'Method: calculated from current authorized results',narrativeCaution:'The model can be wrong. Verify against the SQL and data; numeric trends are illustrative linear extrapolations.',narrativeStale:'Current data or permissions changed. The historical analysis is hidden.',forecastUnavailable:'This result is not an ordered numeric or date series with at least three rows. Only a text outlook is available.',forecastMethod:'Illustrative linear trend'});
Object.assign(copy['zh-CN'], {recommendations:'推荐问题',recommendationSource:'推荐问题的数据源',recommendationQuestions:'每行一个问题，最多 20 个',recommendationPlaceholder:'例如：按地区查看销售额',recommendationNote:'推荐问题只填入提问框；点击发送后仍按当前权限执行并审计。',recommendationInvalid:'最多 20 个问题，每个问题不超过 500 字。'});
Object.assign(copy.en, {recommendations:'Suggestions',recommendationSource:'Datasource for suggestions',recommendationQuestions:'One question per line, up to 20',recommendationPlaceholder:'For example: show revenue by region',recommendationNote:'A suggestion only fills the composer. Submitting it still checks current permissions and records an audit.',recommendationInvalid:'Use at most 20 questions, each at most 500 characters.'});
Object.assign(copy['zh-CN'], {exportCSV:'导出 CSV',exportXLSX:'导出 XLSX',exporting:'正在按当前权限准备导出…'});
Object.assign(copy.en, {exportCSV:'Export CSV',exportXLSX:'Export XLSX',exporting:'Preparing export under current permissions…'});
Object.assign(copy['zh-CN'], {usage:'执行详情',usageStarted:'开始时间',usageFinished:'完成时间',usageDuration:'耗时',usageTokens:'消耗 Token',usageStepsEmpty:'暂无阶段明细',seconds:'秒'});
Object.assign(copy.en, {usage:'Execution details',usageStarted:'Started',usageFinished:'Finished',usageDuration:'Duration',usageTokens:'Tokens used',usageStepsEmpty:'No step trace is available',seconds:'seconds'});
Object.assign(copy['zh-CN'], {accountSettings:'账号设置',passwordNote:'修改密码后，当前会话及其他已登录会话都需要重新登录。',currentPassword:'当前密码',newPassword:'新密码',changePassword:'修改密码',passwordChanged:'密码已修改，请重新登录。'});
Object.assign(copy.en, {accountSettings:'Account settings',passwordNote:'Changing your password signs out this and all other sessions.',currentPassword:'Current password',newPassword:'New password',changePassword:'Change password',passwordChanged:'Password changed. Sign in again.'});
Object.assign(copy['zh-CN'], {keysTitle:'API Key',keysIntro:'每个账户最多 5 个密钥。密钥只用于受支持的接口；关闭或删除后立即失效。请妥善保管 Secret Key。',keysCreate:'创建密钥',keysEmpty:'尚未创建密钥。',keysAccess:'Access Key',keysSecret:'Secret Key',keysCopy:'复制',keysReveal:'显示',keysHide:'隐藏',keysDisable:'停用',keysEnable:'启用',keysDelete:'删除',keysConfirmDelete:'确定删除这个 API Key？',keysLimit:'已达到 5 个密钥的上限。',keysSaved:'密钥状态已更新。',keysDeleted:'密钥已删除。',keysCreated:'密钥已创建；请安全保存。',keysCopyFailed:'复制失败，请先显示后手动复制。'});
Object.assign(copy.en, {keysTitle:'API Key',keysIntro:'Each account can hold up to five keys. Keys work only with supported APIs and are revoked immediately when disabled or deleted. Protect your Secret Key.',keysCreate:'Create key',keysEmpty:'No keys yet.',keysAccess:'Access Key',keysSecret:'Secret Key',keysCopy:'Copy',keysReveal:'Show',keysHide:'Hide',keysDisable:'Disable',keysEnable:'Enable',keysDelete:'Delete',keysConfirmDelete:'Delete this API key?',keysLimit:'The five-key limit has been reached.',keysSaved:'Key status updated.',keysDeleted:'Key deleted.',keysCreated:'Key created. Store it securely.',keysCopyFailed:'Copy failed. Show the key and copy it manually.'});
Object.assign(copy['zh-CN'], {usersNav:'用户管理',usersTitle:'用户管理',usersIntro:'创建和查看账号，管理工作空间成员关系及启停状态。管理变更会留下审计。',usersSearch:'搜索账号、姓名或邮箱',usersWorkspace:'工作空间',usersMember:'已加入当前空间',usersNotMember:'未加入当前空间',usersGrant:'加入空间',usersRevoke:'移出空间',confirmRevokeUser:'移出此用户并撤销其旧会话？',usersEnabled:'已启用',usersDisabled:'已停用',usersDisable:'停用',usersEnable:'启用',usersEmpty:'没有匹配的用户',usersCount:'位用户',usersCountOne:'位用户',confirmDisableUser:'停用此用户并撤销其全部会话？',usersSaved:'用户状态已更新',usersMemberSaved:'成员关系已更新'});
Object.assign(copy.en, {usersNav:'Users',usersTitle:'Users',usersIntro:'Create and review accounts, manage workspace membership and enable or disable users. Management changes are audited.',usersSearch:'Search account, name or email',usersWorkspace:'Workspace',usersMember:'Member of this workspace',usersNotMember:'Not a member',usersGrant:'Add to workspace',usersRevoke:'Remove from workspace',confirmRevokeUser:'Remove this user and revoke old sessions?',usersEnabled:'Active',usersDisabled:'Disabled',usersDisable:'Disable',usersEnable:'Enable',usersEmpty:'No matching users',usersCount:'users',usersCountOne:'user',confirmDisableUser:'Disable this user and revoke all sessions?',usersSaved:'User status updated',usersMemberSaved:'Workspace membership updated'});
Object.assign(copy['zh-CN'], {usersCreate:'新增本地用户',usersCreateNote:'设置初始密码并选择当前工作空间。密码只在此提交一次。',usersName:'姓名',usersEmail:'邮箱',usersInitialPassword:'初始密码（12–72 字符）',usersCreateSubmit:'创建用户',usersCreated:'用户已创建'});
Object.assign(copy.en, {usersCreate:'Create local user',usersCreateNote:'Set an initial password and use the selected workspace. The password is submitted only once.',usersName:'Name',usersEmail:'Email',usersInitialPassword:'Initial password (12–72 characters)',usersCreateSubmit:'Create user',usersCreated:'User created'});
Object.assign(copy['zh-CN'], {usersImport:'批量导入用户',usersImportNote:'下载模板并填写工作空间名称；部署者须先配置初始密码。目前仅导入 XLS/XLSX 中的本地普通成员，其他行进入错误报告。',usersImportTemplate:'下载模板',usersImportFile:'用户 XLS/XLSX 文件（最多 4 MiB）',usersImportSubmit:'开始导入',usersImportErrors:'下载错误报告',usersImportResult:'导入成功 {success} 条，失败 {error} 条。',usersImportPassword:'请部署者先配置批量导入的初始密码。'});
Object.assign(copy.en, {usersImport:'Import users',usersImportNote:'Download the template and enter workspace names. The deployer must configure an initial password first. Only local members in XLS/XLSX files are imported; other rows enter the error report.',usersImportTemplate:'Download template',usersImportFile:'User XLS/XLSX file (up to 4 MiB)',usersImportSubmit:'Import users',usersImportErrors:'Download error report',usersImportResult:'Imported {success} users; {error} failed.',usersImportPassword:'Ask the deployer to configure the initial password for imports.'});
Object.assign(copy['zh-CN'], {usersEdit:'编辑资料',usersUpdated:'用户资料已更新'});
Object.assign(copy.en, {usersEdit:'Edit details',usersUpdated:'User details updated'});
Object.assign(copy['zh-CN'], {usersVariablesTitle:'系统变量绑定',usersVariablesNote:'仅管理当前工作空间的取值；行权限尚未使用这些绑定。',usersVariablesEmpty:'当前没有可选变量。',usersVariable:'变量',usersVariableValue:'取值',usersVariableChoose:'请选择变量',usersVariableMissing:'变量已不可用，请移除此绑定',usersVariableAdd:'+ 添加绑定',usersVariableInvalid:'请检查变量、取值和范围。',usersVariableOtherWorkspace:'切换右侧账号的当前工作空间后才能编辑此空间的变量绑定。',usersVariableReadFailed:'变量列表读取失败，当前不能编辑绑定。',usersVariableNeedsMembership:'先把用户加入当前工作空间，再设置变量绑定。'});
Object.assign(copy.en, {usersVariablesTitle:'System variable assignments',usersVariablesNote:'Manage values in the current workspace only. Row permissions do not yet use these assignments.',usersVariablesEmpty:'No variables are available in this workspace.',usersVariable:'Variable',usersVariableValue:'Value',usersVariableChoose:'Choose a variable',usersVariableMissing:'Variable unavailable; remove this assignment',usersVariableAdd:'+ Add assignment',usersVariableInvalid:'Check the variable, selected values and range.',usersVariableOtherWorkspace:'Switch your account to this workspace before editing its variable assignments.',usersVariableReadFailed:'The variable list could not be loaded. Assignments cannot be edited.',usersVariableNeedsMembership:'Add this user to the current workspace before assigning variables.'});
Object.assign(copy['zh-CN'], {usersResetPassword:'重置密码',usersResetNote:'重置后，该用户所有旧会话将失效。',usersPasswordReset:'密码已重置'});
Object.assign(copy.en, {usersResetPassword:'Reset password',usersResetNote:'Resetting invalidates all of this user’s old sessions.',usersPasswordReset:'Password reset'});
Object.assign(copy['zh-CN'], {workspaceCreate:'创建工作空间',workspaceName:'名称',workspaceCreateSubmit:'创建',workspaceCreated:'工作空间已创建'});
Object.assign(copy.en, {workspaceCreate:'Create workspace',workspaceName:'Name',workspaceCreateSubmit:'Create',workspaceCreated:'Workspace created'});
Object.assign(copy['zh-CN'], {workspaceEdit:'重命名工作空间',workspaceUpdated:'工作空间已更新',workspaceDelete:'删除空工作空间',workspaceDeleted:'工作空间已删除',workspaceDeleteConfirm:'确定删除这个空工作空间？已有成员或数据时会拒绝删除。'});
Object.assign(copy.en, {workspaceEdit:'Rename workspace',workspaceUpdated:'Workspace updated',workspaceDelete:'Delete empty workspace',workspaceDeleted:'Workspace deleted',workspaceDeleteConfirm:'Delete this empty workspace? A workspace with members or data will be rejected.'});
Object.assign(copy['zh-CN'], {currentWorkspace:'当前工作空间',workspaceSwitching:'正在切换工作空间…'});
Object.assign(copy.en, {currentWorkspace:'Current workspace',workspaceSwitching:'Switching workspace…'});
Object.assign(copy['zh-CN'], {variablesNav:'系统变量',variablesTitle:'系统变量',variablesIntro:'管理当前工作空间的变量。已启用的受控行权限可引用成员绑定的变量值。',variablesAdd:'新增变量',variablesEdit:'编辑变量',variablesName:'名称',variablesType:'类型',variablesText:'文本',variablesKV:'键值',variablesKey:'键',variablesValue:'值',variablesAddPair:'+ 添加键值',variablesRemovePair:'移除',variablesNumber:'数字',variablesDate:'日期时间',variablesValues:'值（每行一个）',variablesEmpty:'暂无变量',variablesDelete:'删除变量',variablesDeleteConfirm:'确定删除这个变量？',variablesSaved:'变量已保存',variablesDeleted:'变量已删除'});
Object.assign(copy.en, {variablesNav:'System variables',variablesTitle:'System variables',variablesIntro:'Manage variables in this workspace. Active controlled row filters can use values assigned to members.',variablesAdd:'Add variable',variablesEdit:'Edit variable',variablesName:'Name',variablesType:'Type',variablesText:'Text',variablesKV:'Key/value',variablesKey:'Key',variablesValue:'Value',variablesAddPair:'+ Add pair',variablesRemovePair:'Remove',variablesNumber:'Number',variablesDate:'Date and time',variablesValues:'Values (one per line)',variablesEmpty:'No variables yet',variablesDelete:'Delete variable',variablesDeleteConfirm:'Delete this variable?',variablesSaved:'Variable saved',variablesDeleted:'Variable deleted'});
Object.assign(copy['zh-CN'], {variablesFrom:'起始值',variablesTo:'结束值'});
Object.assign(copy.en, {variablesFrom:'From',variablesTo:'To'});
Object.assign(copy['zh-CN'], {variablesNumber:'数值区间',variablesDate:'日期区间'});
Object.assign(copy.en, {variablesNumber:'Number range',variablesDate:'Date range'});
Object.assign(copy['zh-CN'], {usersDelete:'删除用户',usersDeleted:'用户已删除',confirmDeleteUser:'确定删除此用户及其在 AgentSQL 中的个人数据？此操作无法撤销。'});
Object.assign(copy.en, {usersDelete:'Delete user',usersDeleted:'User deleted',confirmDeleteUser:'Delete this user and their private data in AgentSQL? This cannot be undone.'});
Object.assign(copy['zh-CN'], {fileStart:'Excel 文件问数',fileChecks:'导入检测',importFile:'导入 CSV/XLSX',importName:'数据源名称',importChoose:'选择文件（最多 4 MiB）',importPreview:'预览工作表',importSave:'导入并创建数据源',importRows:'行',importNoSheets:'请选择至少一个工作表。',importReady:'预览完成。选择工作表和字段类型后创建数据源。',importWorking:'正在通过受控网关导入并创建数据源…',importDone:'数据源已创建。',importFileChanged:'文件已更换，请重新预览。'});
Object.assign(copy.en, {fileStart:'Ask about a spreadsheet',fileChecks:'Import checks',importFile:'Import CSV/XLSX',importName:'Datasource name',importChoose:'Choose a file (up to 4 MiB)',importPreview:'Preview sheets',importSave:'Import and create datasource',importRows:'rows',importNoSheets:'Select at least one sheet.',importReady:'Preview ready. Choose sheets and field types, then create the datasource.',importWorking:'Importing through the controlled gateway…',importDone:'Datasource created.',importFileChanged:'File changed. Preview it again.'});
Object.assign(copy['zh-CN'], {deleteSource:'删除文件数据源',deleteSourcePrompt:'删除这个文件数据源及其托管表？此操作无法撤销。',sourceDeleted:'文件数据源已删除。'});
Object.assign(copy.en, {deleteSource:'Delete file datasource',deleteSourcePrompt:'Delete this file datasource and its managed tables? This cannot be undone.',sourceDeleted:'File datasource deleted.'});
Object.assign(copy['zh-CN'], {sourceSelect:'管理可查询的表',sourceSelectIntro:'仅已勾选的表会在此数据源中显示；取消全部勾选会关闭该数据源的查询。',sourceSelectSave:'保存选表',sourceSelectionSaved:'选表范围已保存。'});
Object.assign(copy.en, {sourceSelect:'Manage queryable tables',sourceSelectIntro:'Only selected tables are visible in this datasource. Clearing every selection blocks queries through it.',sourceSelectSave:'Save table selection',sourceSelectionSaved:'Table selection saved.'});
Object.assign(copy['zh-CN'], {sourceRemarks:'管理备注',sourceRemarkTable:'编辑表备注',sourceRemarkField:'编辑字段备注',sourceRemarkPrompt:'备注（最多 500 字；留空即清除）',sourceRemarkSaved:'备注已保存。',sourceRemarkExport:'导出备注 XLSX',sourceRemarkTemplate:'下载备注模板',sourceRemarkImport:'导入备注 XLSX',sourceRemarkChoose:'选择备注文件（最多 4 MiB）',sourceRemarkImported:'备注已导入。',sourceRemarkExported:'备注文件已下载。'});
Object.assign(copy.en, {sourceRemarks:'Manage remarks',sourceRemarkTable:'Edit table remark',sourceRemarkField:'Edit field remark',sourceRemarkPrompt:'Remark (up to 500 characters; clear to remove)',sourceRemarkSaved:'Remark saved.',sourceRemarkExport:'Export remarks XLSX',sourceRemarkTemplate:'Download remark template',sourceRemarkImport:'Import remarks XLSX',sourceRemarkChoose:'Choose remark file (up to 4 MiB)',sourceRemarkImported:'Remarks imported.',sourceRemarkExported:'Remark workbook downloaded.'});
Object.assign(copy['zh-CN'], {sourceFieldEnable:'启用字段',sourceFieldDisable:'停用字段',sourceFieldSaved:'字段状态已保存。',sourceFieldDisabled:'已停用'});
Object.assign(copy.en, {sourceFieldEnable:'Enable field',sourceFieldDisable:'Disable field',sourceFieldSaved:'Field status saved.',sourceFieldDisabled:'Disabled'});
Object.assign(copy['zh-CN'], {sourceTableEnable:'启用表',sourceTableDisable:'停用表',sourceTableSaved:'表状态已保存。',sourceTableDisabled:'表已停用'});
Object.assign(copy.en, {sourceTableEnable:'Enable table',sourceTableDisable:'Disable table',sourceTableSaved:'Table status saved.',sourceTableDisabled:'Table disabled'});
Object.assign(copy['zh-CN'], {sourceRelations:'表关系',sourceRelationsIntro:'关系只为问数提供描述提示；查询仍按当前网关权限执行。',sourceRelationFromTable:'来源表',sourceRelationFromField:'来源字段',sourceRelationToTable:'目标表',sourceRelationToField:'目标字段',sourceRelationAdd:'添加关系',sourceRelationRemove:'移除',sourceRelationEmpty:'尚未配置表关系。',sourceRelationNeedTables:'至少需要两张当前可见且已选中的表，才能添加关系。'});
Object.assign(copy.en, {sourceRelations:'Table relationships',sourceRelationsIntro:'Relationships provide descriptive Q&A hints. Queries still use current gateway permissions.',sourceRelationFromTable:'Source table',sourceRelationFromField:'Source field',sourceRelationToTable:'Target table',sourceRelationToField:'Target field',sourceRelationAdd:'Add relationship',sourceRelationRemove:'Remove',sourceRelationEmpty:'No table relationships yet.',sourceRelationNeedTables:'At least two currently visible, selected tables are needed to add a relationship.'});
Object.assign(copy['zh-CN'], {removeDatabaseSource:'移除数据库数据源',removeDatabasePrompt:'从 AgentSQL 问数中移除此数据源？历史查询将不能再读取它；重新接入须使用新的数据源 ID。网关绑定和数据库账号仍由运维人员管理。',databaseSourceRemoved:'数据库数据源已从问数中移除。'});
Object.assign(copy.en, {removeDatabaseSource:'Remove database datasource',removeDatabasePrompt:'Remove this datasource from AgentSQL Q&A? Historical queries will no longer read it; reconnecting requires a new datasource ID. The gateway binding and database account remain operator-managed.',databaseSourceRemoved:'Database datasource removed from Q&A.'});
Object.assign(copy['zh-CN'], {modelsNav:'模型配置',modelsTitle:'模型配置',modelsIntro:'管理当前工作空间问数使用的模型。密钥不会回显；修改后立即影响本地问数，请先验证模型服务。',modelsName:'显示名称',modelsBase:'模型标识',modelsEndpoint:'API 地址',modelsKey:'新 API Key（留空则保持原值）',modelsMaxTokens:'最大输出 Token（0 为默认）',modelsTemperature:'温度（0–1）',modelsReload:'重新读取',modelsKeySet:'已保存密钥；输入新值才会替换。',modelsKeyEmpty:'当前未保存 API Key。',modelsSaved:'模型配置已保存并写入审计。',modelsMissing:'当前工作空间尚未配置模型；填写下方信息即可创建。'});
Object.assign(copy.en, {modelsNav:'Model settings',modelsTitle:'Model settings',modelsIntro:'Manage the model used for Q&A in this workspace. The API key is never shown. Changes affect local Q&A immediately; verify the model service first.',modelsName:'Display name',modelsBase:'Model ID',modelsEndpoint:'API URL',modelsKey:'New API key (leave blank to keep current)',modelsMaxTokens:'Maximum output tokens (0 uses default)',modelsTemperature:'Temperature (0–1)',modelsReload:'Reload',modelsKeySet:'A key is saved; enter a new value to replace it.',modelsKeyEmpty:'No API key is saved.',modelsSaved:'Model settings saved with an audit record.',modelsMissing:'No model is configured in this workspace. Fill in the form below to create one.'});
Object.assign(copy['zh-CN'], {modelsSelect:'模型',modelsAdd:'添加模型',modelsSetDefault:'设为默认',modelsDelete:'删除模型',modelsDefault:'默认模型',modelsNew:'新模型',modelsDeleteConfirm:'确认删除当前非默认模型？',modelsDeleted:'模型已删除并写入审计。',modelsSwitched:'默认模型已切换并写入审计。'});
Object.assign(copy.en, {modelsSelect:'Model',modelsAdd:'Add model',modelsSetDefault:'Set as default',modelsDelete:'Delete model',modelsDefault:'Default model',modelsNew:'New model',modelsDeleteConfirm:'Delete this nondefault model?',modelsDeleted:'Model deleted with an audit record.',modelsSwitched:'Default model switched with an audit record.'});
Object.assign(copy['zh-CN'], {modelsSupplier:'供应商',modelsTemperatureExtended:'温度（0–2）',supplierQianfan:'百度千帆',supplierHunyuan:'腾讯混元',supplierTencentCloud:'腾讯云',supplierVolcano:'火山引擎',supplierGeneric:'通用 OpenAI',modelsIntro:'管理问数使用的模型。密钥不会回显；切换默认模型会立即影响本地问数，请先验证模型服务。'});
Object.assign(copy.en, {modelsSupplier:'Supplier',modelsTemperatureExtended:'Temperature (0–2)',supplierQianfan:'Baidu Qianfan',supplierHunyuan:'Tencent Hunyuan',supplierTencentCloud:'Tencent Cloud',supplierVolcano:'Volcano Engine',supplierGeneric:'Generic OpenAI',modelsIntro:'Manage models used for Q&A. Keys are never shown. Switching the default affects local Q&A immediately; verify the model service first.'});
Object.assign(copy['zh-CN'], {modelsCheck:'测试连接',modelsChecking:'正在测试本机模型配置…',modelsCheckSuccess:'模型服务返回成功。测试 SQL 未执行。'});
Object.assign(copy.en, {modelsCheck:'Check connection',modelsChecking:'Checking the locally configured model…',modelsCheckSuccess:'The model responded. Test SQL was not executed.'});
Object.assign(copy['zh-CN'], {modelsDiscover:'获取模型',modelsDiscovering:'正在读取供应商模型列表…',modelsDiscovered:'已获取模型列表，可在模型标识中选择。',modelsDiscoverEmpty:'供应商未返回可选模型。',modelsDiscoverAddress:'请填写公网 HTTPS 模型 API 地址。',modelsDiscoverCredentials:'请检查供应商 API Key。',modelsDiscoverUnsupported:'该供应商未提供模型列表，可手工填写模型标识。',modelsDiscoverTimeout:'读取供应商模型列表超时。',modelsDiscoverInvalid:'供应商返回的模型列表无效。'});
Object.assign(copy.en, {modelsDiscover:'Find models',modelsDiscovering:'Reading the provider model list…',modelsDiscovered:'Select a model from the suggestions.',modelsDiscoverEmpty:'The provider returned no selectable models.',modelsDiscoverAddress:'Enter a public HTTPS provider API URL.',modelsDiscoverCredentials:'Check the provider API key.',modelsDiscoverUnsupported:'This provider has no model list. Enter the model ID manually.',modelsDiscoverTimeout:'Reading the provider model list timed out.',modelsDiscoverInvalid:'The provider returned an invalid model list.'});
Object.assign(copy['zh-CN'], {modelsWorkspaceSettings:'工作空间问数模型',modelsWorkspace:'工作空间',modelsWorkspaceChoice:'问数模型',modelsWorkspaceInherit:'使用全局默认模型',modelsWorkspaceDisabled:'暂停此工作空间问数',modelsWorkspaceUnavailable:'当前模型已不可用',modelsWorkspaceSaved:'已保存工作空间问数模型。',modelsImpact:'以下工作空间的问数或助手会受影响。确认前可先切换这些工作空间的模型。',modelsImpactDefault:'工作空间默认模型'});
Object.assign(copy.en, {modelsWorkspaceSettings:'Workspace question model',modelsWorkspace:'Workspace',modelsWorkspaceChoice:'Question model',modelsWorkspaceInherit:'Use the global default',modelsWorkspaceDisabled:'Pause questions in this workspace',modelsWorkspaceUnavailable:'The current model is unavailable',modelsWorkspaceSaved:'Workspace model saved.',modelsImpact:'This affects questions or assistants in the workspaces below. You can change their model settings before confirming.',modelsImpactDefault:'Workspace default model'});
Object.assign(copy['zh-CN'], {modelsThinking:'思考模式',modelsThinkingDefault:'使用供应商默认',modelsThinkingDisabled:'关闭',modelsThinkingEnabled:'开启'});
Object.assign(copy.en, {modelsThinking:'Thinking mode',modelsThinkingDefault:'Provider default',modelsThinkingDisabled:'Off',modelsThinkingEnabled:'On'});
Object.assign(copy['zh-CN'], {modelsMappings:'授权工作空间',modelsMappingsHint:'勾选可使用该模型的工作空间；全局默认模型无需显式映射也可用于问数。',modelsMappingsSave:'保存映射',modelsMappingsSaved:'工作空间映射已保存并写入审计。',modelsMappingsEmpty:'尚无工作空间可供映射。'});
Object.assign(copy.en, {modelsMappings:'Authorized workspaces',modelsMappingsHint:'Select workspaces that may use this model. The global default remains available for Q&A without an explicit mapping.',modelsMappingsSave:'Save mappings',modelsMappingsSaved:'Workspace mappings saved with an audit record.',modelsMappingsEmpty:'No workspaces are available for mapping.'});
copy['zh-CN'].semanticIntro='术语和 SQL 示例仅作为已授权问数的参考；推荐问题只填入提问框，查询仍按当前权限执行。';
copy.en.semanticIntro='Terms and SQL examples inform authorized Q&A. Suggestions only fill the composer; every query still checks current permissions.';
Object.assign(copy['zh-CN'], {permissionNav:'数据权限',permissionTitle:'数据权限',permissionIntro:'为当前工作空间的成员配置行过滤和列可见性。保存时会按实时数据源结构验证。',permissionNew:'新建规则组',permissionEditor:'编辑规则组',permissionName:'名称',permissionSelectedUsers:'适用成员',permissionItems:'权限项',permissionUsers:'成员',permissionAddItem:'添加权限项',permissionKind:'类型',permissionRow:'行过滤',permissionColumn:'列可见性',permissionTable:'表',permissionField:'字段',permissionOperator:'条件',permissionValue:'值',permissionIsNull:'为空',permissionNotNull:'不为空',permissionColumnHint:'取消勾选需要隐藏的字段。',permissionSearchUser:'搜索当前工作空间成员',permissionEmpty:'暂无规则组',permissionNoUsers:'尚未选择成员',permissionNoItems:'尚未添加权限项',permissionNoMatches:'没有匹配的成员',permissionChooseSource:'选择数据源',permissionChooseTable:'选择表',permissionChooseHidden:'请至少隐藏一个字段。',permissionInvalid:'请检查名称、成员、权限项和条件。',permissionSaved:'规则组已保存并写入审计。',permissionDeleted:'规则组已删除。',permissionDeleteConfirm:'确定删除这个规则组？'});
Object.assign(copy.en, {permissionNav:'Data permissions',permissionTitle:'Data permissions',permissionIntro:'Configure row filters and column visibility for members of this workspace. Saving checks the live datasource schema.',permissionNew:'New rule group',permissionEditor:'Edit rule group',permissionName:'Name',permissionSelectedUsers:'Affected members',permissionItems:'Permission items',permissionUsers:'members',permissionAddItem:'Add permission item',permissionKind:'Type',permissionRow:'Row filter',permissionColumn:'Column visibility',permissionTable:'Table',permissionField:'Field',permissionOperator:'Condition',permissionValue:'Value',permissionIsNull:'Is null',permissionNotNull:'Is not null',permissionColumnHint:'Clear the fields that should be hidden.',permissionSearchUser:'Search members of this workspace',permissionEmpty:'No rule groups yet',permissionNoUsers:'No members selected',permissionNoItems:'No permission items yet',permissionNoMatches:'No matching members',permissionChooseSource:'Choose datasource',permissionChooseTable:'Choose table',permissionChooseHidden:'Hide at least one field.',permissionInvalid:'Check the name, members, permission items and condition.',permissionSaved:'Rule group saved with an audit record.',permissionDeleted:'Rule group deleted.',permissionDeleteConfirm:'Delete this rule group?'});
Object.assign(copy['zh-CN'], {permissionHidden:'隐藏字段',permissionNone:'无',permissionTreeHint:'先选择字段和条件，再添加到下方的 AND/OR 分组；可以嵌套分组。',permissionGroupLogic:'分组逻辑',permissionAnd:'全部满足（AND）',permissionOr:'任一满足（OR）',permissionAddCondition:'添加当前条件',permissionAddGroup:'添加子分组',permissionReplaceItem:'更新权限项',permissionIn:'属于（IN）',permissionNotIn:'不属于（NOT IN）',permissionLiteral:'固定值',permissionVariable:'系统变量',permissionValueType:'值来源',permissionChooseVariable:'选择变量',permissionUnavailableSource:'数据源已不可用，不能编辑该项。'});
Object.assign(copy.en, {permissionHidden:'Hidden fields',permissionNone:'None',permissionTreeHint:'Choose a field and condition, then add it to an AND/OR group below. Groups can be nested.',permissionGroupLogic:'Group logic',permissionAnd:'All (AND)',permissionOr:'Any (OR)',permissionAddCondition:'Add current condition',permissionAddGroup:'Add subgroup',permissionReplaceItem:'Update permission item',permissionIn:'In',permissionNotIn:'Not in',permissionLiteral:'Literal value',permissionVariable:'System variable',permissionValueType:'Value source',permissionChooseVariable:'Choose variable',permissionUnavailableSource:'Datasource is no longer available; this item cannot be edited.'});
Object.assign(copy['zh-CN'], {permissionUnavailableTable:'表已取消授权或不可见，不能编辑该项。'});
Object.assign(copy.en, {permissionUnavailableTable:'Table is no longer selected or visible; this item cannot be edited.'});
Object.assign(copy['zh-CN'], {metricPicker:'指标口径',metricNone:'按问题生成 SQL',metricVersion:'口径版本',
  metricName:'指标名称',metricSchema:'模式或 MySQL 数据库名',metricTable:'表名',metricColumn:'数值列',metricAggregate:'聚合方式',
  metricCount:'行数',metricSum:'求和',metricAvg:'平均值',metricMin:'最小值',metricMax:'最大值',metricDraft:'草稿',
  metricDraftSaved:'草稿已保存。',metricActive:'生效中',metricPublish:'发布草稿',metricRestore:'恢复此版本',
  metricScope:'关联与分组',metricJoinHelp:'需先在当前数据源登记关联。聚合按匹配行计算。',
  metricJoinFact:'主表关联列',metricJoinSchema:'关联表模式',metricJoinTable:'关联表名',metricJoinKey:'关联表匹配列',
  metricGroupSchema:'分组维度模式',metricGroupTable:'分组维度表',metricGroupColumn:'分组维度列',
  metricVerifiedQuestions:'已验证问题',metricExampleHelp:'每行一个，最多五个，随当前口径发布。',
  metricScopeIncomplete:'请填写完整的关联或分组字段。',
  metricPublishConfirm:'发布这份草稿作为当前口径？',metricRestoreConfirm:'恢复此历史版本为当前口径？'});
Object.assign(copy.en, {metricPicker:'Managed metric',metricNone:'Generate SQL from my question',metricVersion:'Metric version',
  metricName:'Metric name',metricSchema:'Schema or MySQL database',metricTable:'Table name',metricColumn:'Numeric column',metricAggregate:'Aggregation',
  metricCount:'Row count',metricSum:'Sum',metricAvg:'Average',metricMin:'Minimum',metricMax:'Maximum',metricDraft:'Draft',
  metricDraftSaved:'Draft saved.',metricActive:'Active',metricPublish:'Publish draft',metricRestore:'Restore this version',
  metricScope:'Join and grouping',metricJoinHelp:'Register the relationship on this data source first. Aggregates use matching rows.',
  metricJoinFact:'Fact join column',metricJoinSchema:'Lookup schema',metricJoinTable:'Lookup table',metricJoinKey:'Lookup match column',
  metricGroupSchema:'Dimension schema',metricGroupTable:'Dimension table',metricGroupColumn:'Dimension column',
  metricVerifiedQuestions:'Verified questions',metricExampleHelp:'One per line, up to five, published with the metric version.',
  metricScopeIncomplete:'Complete the selected join or grouping fields.',
  metricPublishConfirm:'Publish this draft as the active metric?',metricRestoreConfirm:'Restore this historical version as the active metric?'});
addMetricReviewLabels(copy);
Object.assign(copy['zh-CN'],{knowledgeNotReady:'请等知识库载入完成，如已失效请新建对话。',knowledgeAndMetric:'知识库与已发布指标不能同时使用。'});
Object.assign(copy.en,{knowledgeNotReady:'Wait for libraries to load. Start a new chat if access expired.',knowledgeAndMetric:'Choose either a library or a published metric.'});
Object.assign(copy['zh-CN'],{traceFailed:'问数未返回结果，可展开执行详情检查失败阶段。'});
Object.assign(copy.en,{traceFailed:'No result returned. Open execution details to check the failed stage.'});
const requestedLang=new URLSearchParams(location.search).get('lang');
let lang=(requestedLang==='en'||requestedLang==='zh-CN'?requestedLang:preference('agentsql-chatbi-language'))==='en'?'en':'zh-CN';
let token=readSession();
let current=null,controller=null,sourceList=[],sourceVisible=false,sourceEpoch=0,sourceRelationEpoch=0,selectedSource=null,semanticVisible=false,semanticKind='terms',semanticPage=1,semanticTotalPages=0,semanticEditing=null,suggestionEpoch=0,recommendationEpoch=0,recommendationRevision=null,recommendationItems=[],historyItems=[],historyEpoch=0,importStage=null,isAdmin=false;
let usersVisible=false,usersEpoch=0,userPage=1,userTotalPages=1,userImportReportKey='';
let userVariableDefinitions=null,userCreateVariableEditor=null,userCreateVariableWorkspace='';
let variablesVisible=false,variablesEpoch=0,variablePage=1,variableTotalPages=1,variableEditingID=null;
let modelsVisible=false,modelsEpoch=0,modelRevision=null,modelSelected='default',modelCatalog=[],modelCatalogActive=false;
Object.assign(copy['zh-CN'], {
  supplierBailian:"阿里云百炼", supplierSpark:"讯飞星火",
  modelsIntro:"请使用有当前工作空间访问权的问数系统管理员账号。先保存配置，再测试连接。连接测试只验证已保存的模型，不执行 SQL。获取模型列表仅使用本次输入的密钥。",
  modelsSparkHint:"填 0 使用默认值 2048，或输入 1 到 32768 的整数。首次保存后可测试连接。",
  modelsSparkInvalid:"讯飞星火的最大输出 Token 请填 0 或 1 到 32768 的整数。",
  modelsDiscoveryFailed:"未能获取供应商模型列表。请检查网络与服务状态，也可以手工填写模型标识。",
  modelsGone:"模型或工作空间已不可用。请重新读取，检查所选模型和工作空间授权。",
  modelsSavedReadFailed:"服务已确认保存，但重新读取失败。请核对连接与权限后重新读取，不要重复创建。",
  modelsSaving:"正在保存模型配置…",
  modelsTokenHint:"填 0 使用默认值 2048，或输入 128 到 16384 的整数。首次保存后可测试连接。",
  modelsTokenInvalid:"最大输出 Token 请填 0 或 128 到 16384 的整数，例如 2048。",
  modelsLoginAgain:"请使用有当前工作空间访问权的问数系统管理员账号重新登录。",
  modelsForbidden:"没有模型管理权限，请联系问数系统管理员。",
  modelsConflict:"配置已变更或正在使用，请重新读取，核对后再保存。",
  modelsInvalid:"模型配置未通过校验。请核对供应商、模型标识、API 地址、Token 和温度。远程服务请使用 HTTPS。",
  modelsBusy:"请求过于频繁，请稍后重试。",
  modelsCheckKey:"模型服务拒绝了访问。请核对已保存的 API Key 和该模型的调用权限。",
  modelsCheckAddress:"模型服务找不到接口或模型。请核对模型标识和 API 基础地址，无需填写 /chat/completions。",
  modelsCheckNetwork:"问数服务器无法连接模型服务。请检查地址、网络和证书。",
  modelsCheckTimeout:"模型服务响应超时，请检查模型负载和网络。",
  modelsCheckQuota:"模型服务限流或配额不足，请检查供应商额度并稍后重试。",
  modelsCheckFormat:"模型回复无法用于问数。请确认接口兼容性和输出长度。",
  modelsProbeFailed:"模型测试未通过，请核对已保存的模型配置及服务状态。",
  modelsSaveUnknown:"未确认保存结果，请先重新读取，避免重复创建模型。",
  modelsNetwork:"暂时无法访问问数服务，请检查网络并重试。",
  modelsServiceFailed:"问数服务暂时无法处理配置，请联系运维人员检查服务和存储。",
  modelsKeyRetry:"本次输入的密钥已清空。若需新增或替换，请重新填写。",
  modelsAddressInvalid:"请填写 HTTPS API 基础地址。仅本机回环地址或已由运维批准的连接支持 HTTP。",
  modelsDirty:"请先保存当前修改，再测试连接。",
  dbSetupTitle:"接入数据库",
  dbSetupRole:"数据库连接由安全网关管理。要使用已有数据源，请让管理员为你的问数账号配置个人绑定。",
  dbSetupConnect:"登录安全网关控制台（默认端口 7780），进入「数据源 → 为智能问数接入数据库」。选择已有连接，或新建 PostgreSQL / MySQL 连接。保存后在列表中选中连接并测试。测试通过后仍需授权。",
  dbSetupGrant:"在「权限」里为专用只读 Agent 授予所需表和列权限。在「设置与集成 → 问数与安全网关 → 新增映射」关联当前工作空间、问数用户、网关人员、Agent 和数据源。",
  dbSetupBind:"请运维人员在问数服务器执行 agentsql chatbi connect，核验可见字段并新增个人绑定，无需编写连接文件。重新读取数据源，检查访问后发起首问。要撤权，请在网关停用对应映射并复查。",
  askChecked:'使用此数据源提问',
  dbSetupHint:"请勿把数据库密码、连接凭据或 Agent Key 填入问数对话或上传文件。",
});
Object.assign(copy['en'], {
  supplierBailian:"Alibaba Cloud Model Studio", supplierSpark:"iFlytek Spark",
  modelsIntro:"Use a Q&A system administrator account with access to this workspace. Save before testing. The connection check only tests the saved model and runs no SQL. Model discovery uses only the key you enter here.",
  modelsSparkHint:"Use 0 for the default (2048) or an integer from 1 to 32768. Save before testing.",
  modelsSparkInvalid:"For Spark, enter 0 or a whole number from 1 to 32768.",
  modelsDiscoveryFailed:"Could not retrieve the provider model list. Check connectivity and service availability or enter the model ID manually.",
  modelsGone:"The model or workspace is unavailable. Reload and check your model and workspace permissions.",
  modelsSavedReadFailed:"Save confirmed, but reloading failed. Check connectivity and permissions, then reload before creating another model.",
  modelsSaving:"Saving model settings…",
  modelsTokenHint:"Use 0 for the default (2048) or an integer from 128 to 16384. Save before testing.",
  modelsTokenInvalid:"Enter 0 or an integer from 128 to 16384 for the output token limit, for example 2048.",
  modelsLoginAgain:"Sign in again as a Q&A system administrator with access to this workspace.",
  modelsForbidden:"Ask a Q&A system administrator for access to model settings.",
  modelsConflict:"Configuration changed or is busy. Reload and review before saving.",
  modelsInvalid:"Check the provider, model ID, API URL, token limit and temperature. Use HTTPS for remote endpoints.",
  modelsBusy:"Too many requests. Try again later.",
  modelsCheckKey:"The provider denied access. Check the saved API key and model access.",
  modelsCheckAddress:"Check the model ID and API base URL. Omit /chat/completions.",
  modelsCheckNetwork:"The Q&A server cannot reach the provider. Check the URL, network and certificate.",
  modelsCheckTimeout:"The provider timed out. Check the load and network.",
  modelsCheckQuota:"The provider limited this request. Check quota and try later.",
  modelsCheckFormat:"The response cannot be used for Q&A. Check API compatibility and the output limit.",
  modelsProbeFailed:"The probe failed. Check the saved model and provider status.",
  modelsSaveUnknown:"Save status unknown. Reload before creating another model.",
  modelsNetwork:"Cannot reach the Q&A service. Check the connection and retry.",
  modelsServiceFailed:"The Q&A service cannot complete this operation. Contact operations to check the service and storage.",
  modelsKeyRetry:"The key field was cleared. Re-enter the key to add or replace it.",
  modelsAddressInvalid:"Use an HTTPS API base URL. HTTP requires loopback or an existing operator-approved connection.",
  modelsDirty:"Save your changes before testing.",
  dbSetupTitle:"Connect a database",
  dbSetupRole:"The security gateway manages database connections. Ask an administrator to bind an existing source to your Q&A account.",
  dbSetupConnect:"Sign in to the gateway console (default port 7780). Under Data sources → Connect a database for Q&A, choose an existing connection or create a PostgreSQL or MySQL connection. After saving, select it and test it. Access still requires a grant.",
  dbSetupGrant:"Grant only required tables and columns to a dedicated read-only Agent. Under Settings & integrations → Q&A and Gateway → Add mapping, associate the workspace, Q&A user, gateway user, Agent and source.",
  dbSetupBind:"Have the operator run agentsql chatbi connect on the Q&A server to verify visible fields and create the mapping without a connection file. Check access, then ask a question. Disable the mapping in the gateway to revoke access and check again.",
  askChecked:'Ask using this datasource',
  dbSetupHint:"Keep database passwords, connector credentials and Agent keys out of conversations and uploaded files.",
});
let modelDiscoveryRequest=null,modelDirty=false,modelAllowHTTP=false;
let workspaceModelEpoch=0;
Object.assign(copy['zh-CN'],{
  deviceTitle:'移动端登录会话', deviceNote:'仅显示 v7.1 起登记的会话。请对照手机显示的编号。挂失会撤销该会话，无法远程擦除手机。',
  deviceSignOut:'挂失此会话', deviceNone:'暂无已登记的移动端会话。', deviceConfirm:'确认撤销这个登录会话？', deviceOther:'请切回账号默认工作空间查看。', deviceRetry:'状态未确认。请重新读取后核实。', deviceLoad:'读取设备', deviceCurrent:'当前设备',
  readyCheck:'检查个人绑定', readyAction:'检查访问', readyBound:'已读取可见字段，实际查询时仍会检查权限。', readyMissing:'未找到个人绑定，请联系管理员为当前账号和工作空间配置绑定。',readyDenied:'目前无权读取，请管理员检查数据源映射及表列授权。',readyRetry:'暂时无法确认访问权限，请稍后重试或联系管理员检查网关服务。'
});
Object.assign(copy.en,{
  deviceTitle:'Mobile sessions',deviceNote:'Only sessions registered since v7.1 appear here. Match the ID shown on the phone. Revocation ends a session but cannot erase a phone.',
  deviceSignOut:'Revoke session',deviceNone:'No registered mobile sessions.',deviceConfirm:'Revoke this session?',deviceOther:'Switch to your default workspace to view devices.',deviceRetry:'Status unconfirmed. Reload to check.',deviceLoad:'Load devices',deviceCurrent:'Current device',
  readyCheck:'Personal access',readyAction:'Check access',readyBound:'Visible fields are available. Permissions will be checked again for each query.',readyMissing:'No personal binding found. Ask an administrator to bind this workspace and account.',readyDenied:'Access denied. Ask an administrator to check the mapping and table or column grants.',readyRetry:'Unable to confirm access. Retry or contact the gateway administrator.'
});
Object.assign(copy['zh-CN'],{
  initialPassword:'当前账号需要更换初始密码。请联系管理员完成重置，再用新密码登录。',
  invalidSession:'登录返回的响应缺少有效会话。请检查问数服务版本和代理配置。',
  sessionExpired:'问数会话已失效，请重新登录。',loginBusy:'尝试次数过多，请稍后再登录。',
  workspaceDenied:'当前账号没有所需的工作空间权限，请联系管理员核对成员关系。',
  workspaceFailed:'未能加载问数工作空间，请稍后重试。若仍失败，请管理员检查用户信息、工作空间和数据源服务。',
  sessionBlocked:'无法保存会话，请允许本站使用浏览器会话存储后重试。',
  historyFailed:'历史记录暂未加载。可先发起新对话，稍后刷新页面重试。'
});
Object.assign(copy.en,{
  initialPassword:'Your initial password must be changed. Contact the administrator for a reset, then sign in with the new password.',
  invalidSession:'The sign-in response contained no valid session. Check the Q&A service version and proxy.',
  sessionExpired:'Your Q&A session expired. Sign in again.',loginBusy:'Too many attempts. Try signing in later.',
  workspaceDenied:'This account lacks workspace access. Ask the administrator to check membership.',
  workspaceFailed:'The Q&A workspace could not load. Retry or ask the administrator to check the user, workspace and data source services.',
  sessionBlocked:'Allow session storage for this site before signing in again.',
  historyFailed:'History could not load. Start a new conversation or refresh later to retry.'
});
addMetricIntentLabels(copy);
copy['zh-CN'].enterpriseNav='企业权限中心';
copy.en.enterpriseNav='Enterprise access';
const t=key=>copy[lang][key];
copy.en.fileCountIncomplete='Cannot verify a complete row count. This option supports up to 999 visible rows or the lower gateway row limit. No total was returned.';
copy['zh-CN'].fileCountIncomplete='文件行数统计最多支持 999 条可见记录，网关限额更低时以该限额为准。本次结果不完整，未返回总数。';
copy.en.fileCountMethod='Visible row count from a fresh, audited gateway query. The SQL returns one constant per visible row. AgentSQL counts them only when the result is complete.';
copy['zh-CN'].fileCountMethod='当前可见行数来自网关实时查询。SQL 为每条可见记录返回一个常量，AgentSQL 确认结果完整后再统计。';
Object.assign(copy['zh-CN'],{
  askUnconfirmed:'未能确认问数结果。请检查网络并刷新历史记录，避免重复提交。',
  askModelFailed:'模型未能完成本次问数。请检查模型连接和可用表字段，或换一种问法。',
  askGatewayFailed:'网关未能确认查询授权或审计。请先检查个人访问、表列权限和网关状态。',
  askChanged:'对话状态已变化或仍在执行。请先刷新历史记录，再决定是否重试。',
  askMissing:'对话或数据源已不可用。请重新选择数据源并新建对话。',
  askUnavailable:'问数服务暂时不可用。请稍后查看历史记录，确认结果后再重试。',
  askInterrupted:'回答传输中断，未能确认最终结果。请先查看历史记录，避免重复提交。',
  askReload:'已收到完成通知，但未能读取结果。请先刷新历史记录，避免重复提交。',
  askInvalid:'无法处理当前问题或所选指标。请检查输入和指标版本。'
});
Object.assign(copy.en,{
  askUnconfirmed:'The result could not be confirmed. Check connectivity and refresh history before resubmitting.',
  askModelFailed:'The model could not complete the question. Check model connectivity and available fields or rephrase.',
  askGatewayFailed:'The gateway could not confirm authorization or auditing. Check access, grants and gateway status.',
  askChanged:'The conversation changed or is busy. Refresh history before retrying.',
  askMissing:'The conversation or source is unavailable. Select a source and start a new conversation.',
  askUnavailable:'Q&A is temporarily unavailable. Check history before retrying.',
  askInterrupted:'The answer stream was interrupted. Check history before submitting again.',
  askReload:'The request finished, but the result could not be read. Refresh history before resubmitting.',
  askInvalid:'Check the question and selected metric version.'
});
Object.assign(copy['zh-CN'],{
  checkSource:'使用前检查',checkFiles:'检查 Excel 配置',
  askDenied:'当前请求被拒绝，请联系管理员核对数据范围。',askApproval:'查询需要审批，请联系审批人确认后再操作。',askTimeout:'请求超时，请先查看历史确认结果，避免重复提交。'
});
Object.assign(copy.en,{
  checkSource:'Check readiness',checkFiles:'Check Excel setup',
  askDenied:'Request denied. Contact your administrator to check access.',askApproval:'Approval required. Check with an approver before proceeding.',askTimeout:'Timed out. Review history before resubmitting.'
});
function askFailureText(code,httpStatus){
  if(httpStatus===401)return 'sessionExpired';
  if(code==='pending_approval')return 'askApproval';
  if(code==='access_denied')return 'askDenied';
  if(code==='timed_out'||httpStatus===408||httpStatus===504)return 'askTimeout';
  switch(code){
    case 'session_expired':return 'sessionExpired';
    case 'model_failed':return 'askModelFailed';
    case 'gateway_unconfirmed':return 'askGatewayFailed';
    case 'conversation_changed':return 'askChanged';
    case 'resource_unavailable':return 'askMissing';
    case 'service_unavailable':return 'askUnavailable';
    case 'incomplete':return 'askInterrupted';
  }
  switch(httpStatus){
    case 401:return 'sessionExpired';
    case 403:return 'askGatewayFailed';
    case 404:return 'askMissing';
    case 409:return 'askChanged';
    case 422:return 'askInvalid';
    case 502:return 'askModelFailed';
    case 503:return 'askUnavailable';
  }
  if(code==='file_count_incomplete')return 'fileCountIncomplete';
  if(code==='query_shape_unsupported')return 'queryShapeUnsupported';
  return 'askUnconfirmed';
}
copy.en.queryShapeUnsupported='The current PostgreSQL column authorization mode does not support this query shape.';
copy['zh-CN'].queryShapeUnsupported='当前 PostgreSQL 列授权模式不支持这类查询。';
function translate(){document.documentElement.lang=lang;document.querySelectorAll('[data-i18n]').forEach(el=>{el.textContent=t(el.dataset.i18n)});document.querySelectorAll('.history-action').forEach(el=>{el.title=t(el.dataset.i18n)});document.querySelectorAll('[data-placeholder]').forEach(el=>{el.placeholder=t(el.dataset.placeholder)});$('language').textContent=lang==='en'?'简体中文':'English';$('login-language').textContent=$('language').textContent;}
copy['zh-CN'].firstWalk='首次问数';copy.en.firstWalk='First query';
function theme(value){document.documentElement.dataset.theme=value;preference('agentsql-chatbi-theme',value);}
theme(preference('agentsql-chatbi-theme')||(matchMedia('(prefers-color-scheme: dark)').matches?'dark':'light'));translate();
function status(message,error=false){$('status').textContent=message;$('status').classList.toggle('error',error);}
function node(tag,text,cls){const el=document.createElement(tag);if(text!==undefined)el.textContent=text;if(cls)el.className=cls;return el;}
async function api(path,body,method=body===undefined?'GET':'POST',signal){
  const requestToken=token,multipart=body instanceof FormData;
  const response=await fetch(apiRoot+path,{method,headers:{...(multipart?{}:{'Content-Type':'application/json'}),...(requestToken?{'X-SQLBOT-TOKEN':'Bearer '+requestToken}:{})},body:body===undefined?undefined:multipart?body:JSON.stringify(body),signal});
  if(response.status===401&&token===requestToken){
    const fromModelSettings=isModelRequest(path)||(modelsVisible&&path==='/system/workspace');
    if($('account-dialog').open)$('account-dialog').close();
    filePanel.clear();dashboard.setActor(null);clearConversation();token='';historyEpoch++;historyItems=[];renderHistory();
    saveSession('');if($('key-dialog').open)$('key-dialog').close();
    hideUsers();hideVariables();hideModels();chatSettings.hide();$('users-list').replaceChildren();$('variable-list').replaceChildren();
    $('workspace').hidden=true;$('login').hidden=false;$('login-tools').hidden=false;
    $('login-error').textContent=t(fromModelSettings?'modelsLoginAgain':'sessionExpired');
  }
  if(!response.ok){const error=new Error(t('failed'));error.status=response.status;error.reference=response.headers.get('X-AgentSQL-Reference');error.reason=response.headers.get('X-AgentSQL-Model-Issue');error.fileIssue=response.headers.get('X-AgentSQL-File-Issue');throw error;}
  const envelope=await response.json();if(envelope.code!==0)throw new Error(t('failed'));return envelope.data;
}
const firstQuery=setupFirstQuery({get:$,node,api,language:()=>lang,session:()=>token,
  admin:()=>isAdmin,available:()=>!!token&&!current&&!controller&&!$('workspace').hidden&&!$('composer-wrap').hidden,
  openFiles:showSources});
const preflight=setupPreflight({get:$,api,node,resetGuide:firstQuery.clear,session:()=>token,admin:()=>isAdmin,language:()=>lang});
const filePanel=setupFileWorkspace({api,node,get:$,language:()=>lang,clearPreview:clearImportStage,
  session:()=>token&&isAdmin&&sourceVisible&&!$('workspace').hidden?token:''});
const dashboard=setupDashboard({api,t,node,get:$,setupScreenLinks,setupScreenPublication,compareBasis,prepareMetric});
let keyMetricSessionReady=false;
const keyMetrics=setupKeyMetrics({api,get:$,node,language:()=>lang,session:()=>keyMetricSessionReady?token:'',
  workspace:()=>$('account-workspace').value,
  visible:()=>!document.hidden&&!current&&!controller&&!$('workspace').hidden&&!$('welcome').hidden});
document.addEventListener('visibilitychange',()=>{if(document.hidden)keyMetrics.clear();else void keyMetrics.load();});
window.addEventListener('pagehide',keyMetrics.clear);
window.addEventListener('pageshow',event=>{if(event.persisted)void keyMetrics.load();});
const metricVisibility=new MutationObserver(()=>{if($('welcome').hidden||$('workspace').hidden)keyMetrics.clear();});
for(const target of [$('welcome'),$('workspace')])metricVisibility.observe(target,{attributes:true,attributeFilter:['hidden']});
let conversationEpoch=0,conversationTarget=null;
function clearConversation(){
  preflight.clear();
  keyMetrics.clear();
  details.clear();knowledge.reset();metricIntent.invalidate();
  conversationEpoch++;current=null;conversationTarget=null;dashboard.setRecords(null);
  $('conversation').replaceChildren();$('welcome').hidden=false;$('datasource').disabled=false;
  return conversationEpoch;
}
const assistants=setupAssistants({api,node,get:$,canOpen:()=>!controller});
const qaDisplay={sql:true,log:true};
const details=setupExecutionDetails({api,node,language:()=>lang,session:()=>token,
  flags:()=>qaDisplay,workspace:()=>$('account-workspace').value});
document.addEventListener('visibilitychange',()=>{if(document.hidden)details.clear();});
window.addEventListener('pagehide',details.clear);
const chatSettings=setupChatSettings({api,node,get:$,canOpen:()=>!controller,onChange:value=>{details.clear();qaDisplay.sql=!!value.show_sql;qaDisplay.log=!!value.show_log;}});
const supportDesk=setupSupportDesk({node,get:$,api,session:()=>token,admin:()=>isAdmin,language:()=>lang});
function refreshAccess(){
  clearConversation();
  $('welcome').hidden=semanticVisible;
  historyEpoch++;historyItems=[];renderHistory();
  if(token)void history().catch(()=>{});
}
const knowledge=setupKnowledge({api,get:$,node,language:()=>lang,sources:()=>sourceList,session:()=>token,
  admin:()=>isAdmin&&semanticVisible&&!!token,changed:refreshAccess,resetIntent:()=>{
    metricIntent.invalidate();
    if(knowledge.pick())$('question-metric').value='';
    $('question-metric-box').hidden=!!knowledge.pick()||!availableMetrics.size;
    showMetricQuestions();
  }});
const enterprise=setupEnterpriseAccess({api,t,node,get:$,canOpen:()=>!controller&&isAdmin&&!$('enterprise-nav').hidden,
  session:()=>token,sources:()=>sourceList,language:()=>lang});
const permissions=setupDataPermissions({api,t,node,get:$,canOpen:()=>!controller&&isAdmin});
const metrics=setupManagedMetrics({api,t,node,get:$,canEdit:()=>isAdmin&&semanticVisible,
  session:()=>token,refresh:loadSemantics});
let metricEpoch=0;
let availableMetrics=new Map();
let metricSource='';
const metricIntent=setupMetricIntent({get:$,t,status,showMetricQuestions,
  readContext:()=>({controller,token,current,conversationEpoch,metricEpoch,availableMetrics,metricSource})});
function showMetricQuestions(){
  const list=$('metric-verified-question-list'),box=$('metric-verified-questions');
  list.replaceChildren();
  const chosen=$('question-metric').selectedOptions[0];
  const metric=availableMetrics.get(chosen?.value);
  metricIntent.draw(metric);
  if(metric && chosen.dataset.version===String(metric.version)){
    for(const question of metric.verified_questions || []){
      if(typeof question!=='string')continue;
      const button=node('button',question);button.type='button';
      button.onclick=()=>{
        if(controller)return;
        $('question').value=question;$('question').focus();
      };
      list.append(button);
    }
  }
  box.hidden=!list.childElementCount;
}
$('question-metric').onchange=showMetricQuestions;
async function loadMetrics(){
  metricIntent.invalidate();metricSource='';
  const epoch=++metricEpoch,source=$('datasource').value,requestToken=token;
  const picker=$('question-metric'),box=$('question-metric-box');
  box.hidden=true;picker.replaceChildren();availableMetrics=new Map();showMetricQuestions();
  if(!source||!requestToken)return;
  try{
    const items=await api('/agentsql/metrics/available/'+encodeURIComponent(source));
    if(epoch!==metricEpoch||$('datasource').value!==source||token!==requestToken||!items.length)return;
    const automatic=node('option',t('metricNone'));automatic.value='';automatic.dataset.i18n='metricNone';picker.append(automatic);
    for(const item of items){
      const option=node('option',item.name+' · v'+item.version);option.value=String(item.id);option.dataset.version=String(item.version);picker.append(option);
    }
    availableMetrics=new Map(items.map(item=>[String(item.id),item]));
    metricSource=source;
    box.hidden=!!knowledge.pick();
    showMetricQuestions();
  }catch{ /* The current datasource may no longer be available. */ }
}
async function loadSuggestions(){
  void keyMetrics.load();
  if(!current)void knowledge.load();
  void loadMetrics();
  const epoch=++suggestionEpoch,source=$('datasource').value;
  $('suggestions').hidden=true;$('suggestion-list').replaceChildren();
  if(!source||!token)return;
  try{
    const questions=await api('/recommended_problem/get_datasource_recommended/'+encodeURIComponent(source));
    if(epoch!==suggestionEpoch||$('datasource').value!==source||!token)return;
    for(const item of questions){
      if(typeof item.question!=='string'||!item.question.trim())continue;
      const button=node('button',item.question.trim());button.type='button';
      button.onclick=()=>{$('question').value=item.question.trim();$('question').focus();};
      $('suggestion-list').append(button);
    }
    $('suggestions').hidden=!$('suggestion-list').childElementCount;
  }catch{ /* Suggestions are optional; authorization failures never expose stale items. */ }
}
metricIntent.setReview(
  questionReview({get:$,node,language:()=>lang,api,library:()=>knowledge.pick(),status,changed:()=>status(t('metricIntentChanged'),true)}),
  metricCalendar({get:$,node,language:()=>lang,invalidate:metricIntent.invalidate})
);
async function prepareMetric({source,card}){
  if(controller||!token)return;
  const sourceID=String(source),owner=token;
  if(!Array.from($('datasource').options).some(o=>o.value===sourceID)){status(t('metricIntentChanged'),true);return;}
  if($('question').value&&!confirm(lang==='en'?'Replace your draft?':'替换当前草稿？'))return;
  clearConversation();showQA();$('question').value='';$('datasource').value=sourceID;
  const epoch=conversationEpoch;
  await loadMetrics();
  if(token!==owner||epoch!==conversationEpoch||$('datasource').value!==sourceID||controller||$('question').value)return;
  const item=availableMetrics.get(String(card.id));
  if(item?.version!==card.version||card.window&&!item.calendar_columns?.includes(card.window.column)||knowledge.pick()){
    status(t('metricIntentChanged'),true);return;
  }
  $('question-metric').value=String(card.id);
  showMetricQuestions();metricIntent.draw(item,card.window);
  $('question').value=item.name;$('question').focus();
  status(lang==='en'?'Review these conditions before sending.':'已带入看板口径，请核对后发送。');
}
function renderHistory(){
  const nav=$('history');nav.replaceChildren();
  const query=$('history-search').value.trim().toLocaleLowerCase();
  const items=historyItems.filter(item=>String(item.brief||'').toLocaleLowerCase().includes(query));
  if(query&&items.length===0){nav.append(node('p',t('noMatchingChats'),'history-empty'));return;}
  for(const item of items){
    const row=node('div',undefined,'history-row');
    const button=node('button',item.brief,'history-open');button.type='button';
    button.classList.toggle('active',String(item.id)===String(current));button.onclick=()=>open(item.id);
    const rename=node('button',t('renameChat'),'history-action');rename.type='button';rename.title=t('renameChat');rename.dataset.i18n='renameChat';
    rename.onclick=async()=>{
      if(controller)return;
      const brief=window.prompt(t('renamePrompt'),item.brief);if(brief===null)return;
      const name=brief.trim();if(!name||[...name].length>64){status(t('invalidChatName'),true);return;}
      try{await api('/chat/rename',{id:item.id,brief:name});await history();status('');}catch{status(t('failed'),true);}
    };
    const remove=node('button',t('deleteChat'),'history-action');remove.type='button';remove.title=t('deleteChat');remove.dataset.i18n='deleteChat';
    remove.onclick=async()=>{
      if(controller||!window.confirm(t('deletePrompt')))return;
      try{await api('/chat/'+encodeURIComponent(String(item.id)),undefined,'DELETE');
        if(String(item.id)===String(current)||String(item.id)===conversationTarget){$('new-chat').click();}else await history();status('');
      }catch{status(t('failed'),true);}
    };
    row.append(button,rename,remove);nav.append(row);
  }
}
async function history(){
  const epoch=++historyEpoch,requestToken=token,items=await api('/chat/list');
  if(epoch!==historyEpoch||!token||token!==requestToken)return;
  historyItems=items.sort((a,b)=>new Date(b.latest_record_time)-new Date(a.latest_record_time));
  renderHistory();
}
async function enter(signingIn=false){
  dashboard.setActor(null);
  keyMetricSessionReady=false;keyMetrics.clear();
  filePanel.clear();
  const requestToken=token;
  const user=await api('/user/info');
  enterprise.hide();enterprise.setAdmin(false);
  if(!user?.id||!user.oid)throw new Error('profile');
  isAdmin=Boolean(user.isAdmin);
  const parameters=await api('/system/parameter/chat');
  const visible=Object.fromEntries((Array.isArray(parameters)?parameters:[]).map(item=>[item.pkey,item.pval]));
  qaDisplay.sql=visible['chat.show_sql']!=='false';qaDisplay.log=visible['chat.show_log']!=='false';
  if(!isAdmin){hideUsers();$('users-list').replaceChildren();}
  $('account-name').textContent=user.name||user.account;
  const workspaces=await api('/user/ws');
  if(!Array.isArray(workspaces)||!workspaces.some(ws=>String(ws.id)===String(user.oid)))throw new Error('membership');
  $('account-workspace').replaceChildren();
  for(const workspace of workspaces){
    const option=node('option',workspace.name);option.value=String(workspace.id);$('account-workspace').append(option);
  }
  $('account-workspace').value=String(user.oid);
  $('account-workspace').disabled=workspaces.length<2;
  $('account-workspace').parentElement.querySelector('label[for="account-workspace"]').hidden=workspaces.length<2;
  $('account-workspace').hidden=workspaces.length<2;
  if(!requestedLang){
    const saved=preference('agentsql-chatbi-language');
    const server=user.language==='en'||user.language==='en-US'?'en':user.language==='zh-CN'?'zh-CN':null;
    if(saved==='en'||saved==='zh-CN'){
      lang=saved;
      if(server&&server!==saved)try{await api('/user/language',{language:saved},'PUT');}catch{ /* Keep the local display preference if account persistence fails. */ }
    }else if(server){lang=server;preference('agentsql-chatbi-language',lang);}
    translate();
    assistants.language();
  }
  const sources=await api('/datasource/list');
  if(!Array.isArray(sources)||!token||token!==requestToken)throw new Error('sources');
  preflight.clear();$('check-files').hidden=!isAdmin;sourceList=sources;
  $('datasource').replaceChildren();$('term-sources').replaceChildren();$('example-source').replaceChildren();$('recommendation-source').replaceChildren();
  for(const source of sourceList){
    const label=source.name+' · '+source.type;
    for(const target of [$('datasource'),$('term-sources'),$('example-source'),$('recommendation-source')]){
      const option=node('option',label);option.value=String(source.id);target.append(option);
    }
  }
  $('semantics-nav').hidden=!isAdmin;
  $('users-nav').hidden=!isAdmin;
  $('variables-nav').hidden=!isAdmin;
  $('permissions-nav').hidden=!isAdmin;
  enterprise.setAdmin(user.isAdmin===true&&workspaces.some(w=>String(w.id)===String(user.oid)));
  dashboard.setActor(user);
  $('models-nav').hidden=!isAdmin;
  assistants.setAdmin(isAdmin);
  chatSettings.setAdmin(isAdmin);supportDesk.translate();
  assistants.setSources(sourceList);
  $('file-start').hidden=$('source-import').hidden=!isAdmin;
  $('db-setup-steps').hidden=!isAdmin;
  if(signingIn&&!saveSession(requestToken))throw new Error('session-storage');
  keyMetricSessionReady=true;
  $('login').hidden=true;$('login-tools').hidden=true;$('workspace').hidden=false;
  status(sourceList.length?'':t('empty'),!sourceList.length);
  try{await history();}catch(err){
    if(!token||token!==requestToken)throw err;
    historyItems=[];renderHistory();status(t('historyFailed'),true);
  }
  if(!token||token!==requestToken)return;
  const params = new URLSearchParams(location.search);
  const sharedDashboard = params.get('shared_dashboard'),links=params.getAll('screen_link');
  if(links.length){
    await showDashboards();
    if(!token||token!==requestToken)return;
    await dashboard.openShared(links.length===1&&!params.has('shared_dashboard')?links[0]:'','link');
  } else if (/^[a-f0-9]{32}$/.test(sharedDashboard || '')) {
    await showDashboards();
    if(!token||token!==requestToken)return;
    await dashboard.openShared(sharedDashboard);
  } else {
    void loadSuggestions();
  }
}
function show(chat){
  preflight.clear();
  details.clear();
  $('welcome').hidden=true;$('conversation').replaceChildren();
  dashboard.setRecords(chat);
  for(const record of chat.records||[]){
    if(record.first_chat&&!record.question)continue;
    if(record.action==='analysis'||record.action==='predict'){
      const turn=node('article',undefined,'turn'),answer=node('div',undefined,'answer');
      answer.append(node('strong',t(record.action==='analysis'?'analyze':'predict')));
      const content=record.action==='analysis'?record.analysis:record.predict_content;
      answer.append(node('p',content||t('narrativeStale'),'narrative-history'));
      if(content&&record.data)answer.append(node('small',`${t('audit')} #${record.data.audit_reference??record.data.audit_id}`,'dashboard-audit'));
      turn.append(answer);$('conversation').append(turn);continue;
    }
    const turn=node('article',undefined,'turn');turn.append(node('div',record.question,'question-text'));
    const answer=node('div',undefined,'answer');
    if(record.error){answer.append(node('p',t(askFailureText(record.error_code)),'error'));}
    else if(!record.finish){answer.append(node('p',t('unfinished')));}
    else if(record.data){
      const data=record.data;
      answer.append(renderBasis(record,node,lang==='en'));
      if(record.sql?.startsWith('SELECT 1 AS agentsql_visible_row FROM agentsql_files.')&&data.fields?.length===1&&data.fields[0]==='total'){
        answer.append(node('p',t('fileCountMethod'),'audit'));
      }
      if(!data.data?.length){answer.append(node('p',t('noRows')));}
      else{
        const wrap=node('div',undefined,'table-wrap'),table=node('table'),head=node('thead'),hrow=node('tr');
        for(const field of data.fields||[])hrow.append(node('th',field));
        head.append(hrow);table.append(head);
        const body=node('tbody');
        for(const item of data.data){const row=node('tr');for(const field of data.fields||[])row.append(node('td',item[field]===null?'—':String(item[field]??'')));body.append(row);}
        table.append(body);wrap.append(table);
        answer.append(resultChartPanel(data, record.chart, wrap, t, async configuration => {
          if (controller || !record.finish || record.error || record.action || !record.sql) return;
          await showDashboards();
          dashboard.addAnswerCard(record.id, configuration);
        }));
      }
      answer.append(node('div',`${data.data?.length||0} ${t('rows')} · ${t('audit')} #${data.audit_reference??data.audit_id}`,'audit'));
      if (screenSource(record)) {
        const generate = node('button',lang === 'en' ? 'Generate BI screen' : '生成 BI 大屏','export-button bi-generate');
        generate.type = 'button';
        generate.onclick = () => {
          if (!controller && answer.isConnected) dashboard.generate(chat.records,record.id);
        };
        answer.append(generate);
      }
      for(const format of ['csv','xlsx']){
        const exportButton=node('button',t(format==='csv'?'exportCSV':'exportXLSX'),'export-button');
        exportButton.type='button';exportButton.onclick=()=>void downloadExport(record.id,chat.id,format,exportButton);answer.append(exportButton);
      }
      for(const kind of ['analysis','predict']){
        const button=node('button',t(kind==='analysis'?'analyze':'predict'),'export-button');button.type='button';
        const result=node('div',undefined,'narrative-result');
        button.onclick=async()=>{
          button.disabled=true;result.replaceChildren(node('p',t('reading')));answer.append(result);
          try{const data=await api('/agentsql/record/'+encodeURIComponent(String(record.id))+'/'+kind);
            if(!answer.isConnected)return;
            const exact = data.method === 'authorized_result_exact_decimal';
            result.replaceChildren(node('strong',t(kind==='analysis'?'analyze':'predict')),node('p',data.content),node('small',`${t('narrativeScope')}: ${data.analyzed_rows}/${data.total_rows} · ${t('audit')} #${data.audit_reference??data.audit_id} · ${t(exact?'narrativeExactMethod':'narrativeMethod')}`));
            if(!exact) result.append(node('small',t('narrativeCaution')));
            if(kind==='predict'){
              try{
                const forecast=await api('/agentsql/record/'+encodeURIComponent(String(record.id))+'/forecast');
                if(!answer.isConnected)return;
                const table=node('table'),head=node('tr'),body=node('tbody');
                head.append(node('th',forecast.label_field),node('th',forecast.value_field));table.append(node('thead'));table.tHead.append(head);
                for(const point of forecast.points){const row=node('tr');row.append(node('td',point.label),node('td',String(point.value)));body.append(row);}
                table.append(body);const wrap=node('div',undefined,'table-wrap');wrap.append(table);result.append(node('small',`${t('forecastMethod')} · ${t('audit')} #${forecast.audit_id}`),wrap);
              }catch(error){if(!answer.isConnected)return;if(error.status===422)result.append(node('small',t('forecastUnavailable')));else result.replaceChildren(node('p',t('failed'),'error'));}
            }
          }catch{if(answer.isConnected)result.replaceChildren(node('p',t('failed'),'error'));}finally{button.disabled=false;}
        };
        answer.append(button);
      }
    }
    if(record.finish&&qaDisplay.log&&recordID(record.id))answer.append(details.execution(record.id));
    if(record.metric)answer.append(node('p',t('metricVersion')+' · '+record.metric.name+' · v'+record.metric.version,'footnote'));
    if(record.finish&&!record.error&&!record.action&&record.data?.audit_id&&qaDisplay.sql&&recordID(record.id)){
      answer.append(details.sql(record.id));
    }
    turn.append(answer);$('conversation').append(turn);
  }
  $('conversation').scrollTop=$('conversation').scrollHeight;
}
function showFailedExecution(id){
  // A failed stream has no result. Read only the caller's persisted execution
  // details when explicitly opened. Never replay /with_data to explain a failure.
  $('welcome').hidden=true;
  const turn=node('article',undefined,'turn'),answer=node('div',undefined,'answer');
  answer.append(details.execution(id));turn.append(answer);
  $('conversation').replaceChildren(turn);
}
async function downloadExport(id,chatID,format,button){
  if(controller||!token)return;
  const epoch=conversationEpoch,requestToken=token;
  const active=()=>epoch===conversationEpoch&&token===requestToken&&String(current)===String(chatID)&&button.isConnected;
  button.disabled=true;status(t('exporting'));
  try{
    const path=format==='xlsx'?'/chat/record/'+encodeURIComponent(String(id))+'/excel/export/'+encodeURIComponent(String(chatID)):'/agentsql/record/'+encodeURIComponent(String(id))+'/export.csv';
    const response=await fetch(apiRoot+path,{
      headers:{'X-SQLBOT-TOKEN':'Bearer '+requestToken}
    });
    if(!active())return;
    if(response.status===401){clearConversation();token='';saveSession('');$('workspace').hidden=true;$('login').hidden=false;$('login-tools').hidden=false;}
    if(!response.ok||!response.headers.get('X-AgentSQL-Audit-ID')||!response.headers.get('Content-Type')?.includes(format==='xlsx'?'spreadsheetml.sheet':'text/csv'))throw new Error('export');
    const blob=await response.blob();
    if(!active())return;
    const url=URL.createObjectURL(blob),link=document.createElement('a');
    link.href=url;link.download='agentsql-record-'+String(id)+'.'+format;document.body.append(link);link.click();link.remove();
    setTimeout(()=>URL.revokeObjectURL(url),30000);status('');
  }catch{if(epoch===conversationEpoch){clearConversation();status(t('failed'),true);}}finally{button.disabled=false;}
}
function semanticStatus(value,error=false){$('semantic-status').textContent=value;$('semantic-status').classList.toggle('error',error);}
function hideSemanticForm(){$('semantic-form').hidden=true;semanticEditing=null;}
function hideUsers(){usersVisible=false;usersEpoch++;userVariableDefinitions=null;userCreateVariableEditor=null;userImportReportKey='';$('users-import-errors').hidden=true;$('user-create-variables').replaceChildren();$('users').hidden=true;$('users-nav').classList.remove('active');}
function hideVariables(){variablesVisible=false;variablesEpoch++;$('variables').hidden=true;$('variables-nav').classList.remove('active');}
function clearModelView(){
  $('model-form').reset();$('model-key').value='';$('model-key-state').textContent='';
  $('model-mapping-options').replaceChildren();$('model-setting-choice').replaceChildren();
  $('model-setting-workspace').replaceChildren();
}
function hideModels(){permissions.hide();enterprise.hide();knowledge.hide();details.clear();modelWrite=null;modelProbe=null;clearModelView();$('model-select').replaceChildren();modelsVisible=false;modelsEpoch++;workspaceModelEpoch++;modelRevision=null;modelSelected='default';modelCatalog=[];modelCatalogActive=false;clearModelDiscovery();$('model-key').value='';$('model-mapping').hidden=true;$('workspace-model-settings').hidden=true;$('models').hidden=true;$('models-nav').classList.remove('active');}
let modelWrite=null,modelProbe=null;
function modelStatus(message,error=false){$('model-status').textContent=message;$('model-status').classList.toggle('error',error);}
function clearModelDiscovery(){
  modelDiscoveryRequest?.abort();modelDiscoveryRequest=null;
  $('model-discovered').replaceChildren();$('model-discover').disabled=false;
}
async function discoverModels(){
  if(!modelsVisible||modelRevision===null||modelWrite||modelDiscoveryRequest)return;
  const endpoint=$('model-endpoint').value.trim(),key=$('model-key').value;
  if(!endpoint){modelStatus(t('modelsDiscoverAddress'),true);return;}
  if(!modelAddressValid(endpoint)){modelStatus(t('modelsAddressInvalid'),true);return;}
  const request=new AbortController(),epoch=modelsEpoch;
  modelDiscoveryRequest=request;$('model-discover').disabled=true;modelStatus(t('modelsDiscovering'));
  $('model-discovered').replaceChildren();
  const active=()=>modelsVisible&&epoch===modelsEpoch&&modelDiscoveryRequest===request;
  try{
    const result=await api('/system/aimodel/models',{api_domain:endpoint,api_key:key},'POST',request.signal);
    if(!active())return;
    if(result.error_code){
      modelStatus(t(discoveryIssue(result.error_code)),true);return;
    }
    for(const id of result.models){const option=node('option');option.value=id;$('model-discovered').append(option);}
    modelStatus(t(result.models.length?'modelsDiscovered':'modelsDiscoverEmpty'));
    if(result.models.length)$('model-base').focus();
  }catch(error){if(active())modelStatus(t(modelIssue(error,'read')),true);}
  finally{if(active()){modelDiscoveryRequest=null;$('model-discover').disabled=false;}}
}
function checkModelTokens(){
  const input=$('model-max-tokens'),supplier=$('model-supplier').value,valid=tokenLimitValid(input.value,supplier);
  input.setAttribute('aria-invalid',String(!valid));
  $('model-token-error').textContent=valid?'':t(supplier==='5'?'modelsSparkInvalid':'modelsTokenInvalid');
  return valid;
}
$('model-form').addEventListener('input',event=>{
  modelDirty=true;
  if(event.target===$('model-max-tokens'))checkModelTokens();
});
function modelTemperatureRange(){
  const supplier=$('model-supplier').value,rules=modelSupplierRules(supplier),extended=rules.maxTemperature===2;
  $('model-max-tokens').max=String(rules.maxTokens);
  $('model-token-hint').textContent=t(supplier==='5'?'modelsSparkHint':'modelsTokenHint');
  $('model-temperature').max=String(rules.maxTemperature);
  document.querySelector('label[for="model-temperature"]').textContent=t(extended?'modelsTemperatureExtended':'modelsTemperature');
  if(Number($('model-temperature').value)>Number($('model-temperature').max))$('model-temperature').value=$('model-temperature').max;
  $('model-thinking').hidden=!['1','3'].includes(supplier);$('model-thinking-label').hidden=$('model-thinking').hidden;
}
function modelCatalogControls(){
  const busy=!!modelWrite,blocked=busy||modelRevision===null;
  for(const input of $('model-form').querySelectorAll('input,select'))input.disabled=blocked;
  $('model-save').disabled=blocked;
  $('model-discover').disabled=blocked||!!modelDiscoveryRequest;
  $('model-select').disabled=busy;
  $('model-reload').disabled=busy;
  const secondary=!blocked&&modelSelected!=='default'&&modelSelected!=='new'&&modelRevision>0;
  $('model-add').disabled=blocked||!modelCatalog.some(item=>item.default_model)||modelCatalog.length>=101;
  $('model-set-default').disabled=!secondary;$('model-delete').disabled=!secondary;
  $('model-check').disabled=blocked||!!modelProbe||modelRevision===0;
  $('model-mapping-save').disabled=blocked||!modelCatalogActive||modelRevision===0||modelSelected==='new';
}
function workspaceModelStatus(message,error=false){
  const status=$('model-setting-status');status.textContent=message;status.classList.toggle('error',error);
}
async function readWorkspaceModelSettings(){
  const workspace=$('model-setting-workspace').value,epoch=++workspaceModelEpoch;
  const picker=$('model-setting-choice'),button=$('model-setting-save');
  picker.replaceChildren();picker.disabled=true;button.disabled=true;
  if(!modelsVisible||!workspace)return;
  const active=()=>modelsVisible&&workspaceModelEpoch===epoch;
  try{
    const state=await api('/system/workspace/'+encodeURIComponent(workspace)+'/model');
    if(!active())return;
    for(const [id,name] of [['inherit',t('modelsWorkspaceInherit')],['disabled',t('modelsWorkspaceDisabled')],
      ...state.models.map(model=>[String(model.id),model.name||model.base_model])]){
      const option=node('option',name);option.value=id;picker.append(option);
    }
    if(state.enable_custom_model&&state.custom_model&&!state.model_valid){
      const unavailable=node('option',t('modelsWorkspaceUnavailable'));
      unavailable.value='unavailable';unavailable.disabled=true;picker.append(unavailable);picker.value='unavailable';
    }else picker.value=state.enable_custom_model?String(state.custom_model||'disabled'):'inherit';
    workspaceModelStatus(picker.value==='unavailable'?t('modelsWorkspaceUnavailable'):'',picker.value==='unavailable');
    picker.disabled=false;button.disabled=picker.value==='unavailable';
  }catch(error){if(active())workspaceModelStatus(t(modelIssue(error,'read')),true);}
}
async function confirmModelImpact(id,removed){
  const impacts=await api('/system/aimodel/'+encodeURIComponent(id)+'/workspace_impact',removed,'POST');
  if(!impacts.length)return [];
  const lines=impacts.map(impact=>{
    const uses=[...(impact.uses_default?[t('modelsImpactDefault')]:[]),...impact.assistants];
    return impact.workspace_name+' · '+uses.join(', ');
  });
  return confirm(t('modelsImpact')+'\n\n'+lines.join('\n'))?
    impacts.map(impact=>({workspace_id:impact.workspace_id,custom_model:null})):null;
}
async function loadModelMappings(epoch,model){
  const panel=$('model-mapping');panel.hidden=true;$('workspace-model-settings').hidden=true;$('model-mapping-options').replaceChildren();
  if(!modelCatalogActive||!model?.id||modelSelected==='new')return;
  try{
    const [spaces,mapped]=await Promise.all([api('/system/workspace'),api('/system/aimodel/'+encodeURIComponent(model.id)+'/ws_mapping')]);
    if(!modelsVisible||epoch!==modelsEpoch)return;
    const selected=new Set(mapped.map(String));
    for(const space of spaces){
      const label=node('label'),checkbox=node('input');checkbox.type='checkbox';checkbox.value=String(space.id);checkbox.checked=selected.has(String(space.id));
      label.append(checkbox,node('span',space.name||String(space.id)));$('model-mapping-options').append(label);
    }
    if(!spaces.length)$('model-mapping-options').append(node('p',t('modelsMappingsEmpty')));
    $('model-mapping-status').textContent='';$('model-mapping-status').classList.remove('error');panel.hidden=false;
    const workspacePicker=$('model-setting-workspace'),previous=workspacePicker.value;
    workspacePicker.replaceChildren();
    for(const space of spaces){
      const option=node('option',space.name||String(space.id));option.value=String(space.id);workspacePicker.append(option);
    }
    if(spaces.some(space=>String(space.id)===previous))workspacePicker.value=previous;
    $('workspace-model-settings').hidden=!spaces.length;
    if(spaces.length)await readWorkspaceModelSettings();
  }catch(error){if(modelsVisible&&epoch===modelsEpoch){panel.hidden=true;modelStatus(t(modelIssue(error,'read')),true);}return false;}
}
async function loadModel(selected=modelSelected){
  if(!modelsVisible)return;
  clearModelDiscovery();
  workspaceModelEpoch++;
  let defaultRequest=false;modelProbe=null;
  clearModelView();
  const epoch=++modelsEpoch;modelRevision=null;modelDirty=false;modelAllowHTTP=false;modelCatalogControls();$('model-key').value='';$('model-token-error').textContent='';$('model-max-tokens').removeAttribute('aria-invalid');$('model-mapping').hidden=true;$('workspace-model-settings').hidden=true;modelStatus(t('reading'));
  try{
    const [catalog,state]=await Promise.all([api('/agentsql/models'),api('/agentsql/model/catalog-status')]);
    if(!modelsVisible||epoch!==modelsEpoch)return;
    modelCatalog=catalog;modelCatalogActive=Boolean(state.active);
    if(selected!=='default'&&!catalog.some(item=>String(item.id)===selected))selected='default';
    modelSelected=selected;
    const picker=$('model-select');picker.replaceChildren();
    const defaultOption=node('option',t('modelsDefault'));defaultOption.value='default';picker.append(defaultOption);
    for(const item of catalog.filter(item=>!item.default_model)){
      const option=node('option',item.name||item.base_model);option.value=String(item.id);picker.append(option);
    }
    picker.value=selected;
    modelCatalogControls();
    defaultRequest=selected==='default';
    const model=await api(selected==='default'?'/agentsql/model':'/agentsql/models/'+encodeURIComponent(selected));
    if(!modelsVisible||epoch!==modelsEpoch)return;
    modelRevision=model.revision;modelAllowHTTP=model.allow_http===true;modelCatalogControls();
	$('model-supplier').value=String(model.supplier||15);modelTemperatureRange();
    $('model-name').value=model.name||'';$('model-base').value=model.base_model||'';
	$('model-endpoint').value=model.api_domain||'';$('model-max-tokens').value=String(model.max_tokens||0);$('model-temperature').value=model.temperature==null?'':String(model.temperature);
    $('model-thinking').value=model.enable_thinking==null?'default':model.enable_thinking?'enabled':'disabled';
    $('model-key').value='';$('model-key-state').textContent=t(model.has_api_key?'modelsKeySet':'modelsKeyEmpty');modelStatus('');
    return (await loadModelMappings(epoch,model))!==false;
  }catch(error){if(modelsVisible&&epoch===modelsEpoch){
    if(error.status===404&&defaultRequest&&modelSelected==='default'&&!modelCatalog.some(item=>item.default_model)){modelRevision=0;modelCatalogControls();$('model-form').reset();modelTemperatureRange();$('model-key-state').textContent=t('modelsKeyEmpty');modelStatus(t('modelsMissing'));}
    else modelStatus(t(modelIssue(error,'read')),true);
  }}
}
async function showModels(){
  if(controller||!isAdmin)return;
  enterprise.hide();permissions.hide();
  dashboard.hide();assistants.hide();chatSettings.hide();hideUsers();hideVariables();closeMenu();
  sourceVisible=false;sourceEpoch++;$('sources').hidden=true;$('sources-nav').classList.remove('active');
  semanticVisible=false;$('semantics').hidden=true;$('semantics-nav').classList.remove('active');
  $('welcome').hidden=true;$('conversation').hidden=true;$('composer-wrap').hidden=true;
  modelsVisible=true;$('models').hidden=false;$('models-nav').classList.add('active');await loadModel();
}
async function showPermissions(organization=false){
  if(controller||!isAdmin)return;
  dashboard.hide();assistants.hide();chatSettings.hide();hideUsers();hideVariables();hideModels();closeMenu();
  sourceVisible=false;sourceEpoch++;$('sources').hidden=true;$('sources-nav').classList.remove('active');
  semanticVisible=false;$('semantics').hidden=true;$('semantics-nav').classList.remove('active');
  $('welcome').hidden=true;$('conversation').hidden=true;$('composer-wrap').hidden=true;
  if(organization)await enterprise.show();else await permissions.show();
}
function keyStatus(message,error=false){$('key-status').textContent=message;$('key-status').classList.toggle('error',error);}
async function loadAPIKeys(){
  if(!$('key-dialog').open)return;
  try{
    const items=await api('/system/apikey');
    if(!$('key-dialog').open)return;
    const list=$('key-list');list.replaceChildren();
    $('key-create').disabled=items.length>=5;
    if(!items.length){list.append(node('p',t('keysEmpty')));return;}
    for(const item of items){
      const card=node('article',undefined,'key-item'),access=node('code',item.access_key),secret=node('code','••••••••••••'),meta=node('small',new Date(item.create_time).toLocaleString()),actions=node('div',undefined,'key-item-actions');
      const copyAccess=node('button',t('keysCopy')+' '+t('keysAccess')),copySecret=node('button',t('keysCopy')+' '+t('keysSecret'));
      const reveal=node('button',t('keysReveal')),statusButton=node('button',t(item.status?'keysDisable':'keysEnable')),remove=node('button',t('keysDelete'));
      for(const button of [copyAccess,copySecret,reveal,statusButton,remove])button.type='button';
      copyAccess.onclick=async()=>{try{await navigator.clipboard.writeText(item.access_key);}catch{keyStatus(t('keysCopyFailed'),true);}};
      copySecret.onclick=async()=>{try{await navigator.clipboard.writeText(item.secret_key);}catch{keyStatus(t('keysCopyFailed'),true);}};
      reveal.onclick=()=>{const visible=secret.textContent===item.secret_key;secret.textContent=visible?'••••••••••••':item.secret_key;reveal.textContent=t(visible?'keysReveal':'keysHide');};
      statusButton.onclick=async()=>{statusButton.disabled=true;try{await api('/system/apikey/status',{id:item.id,status:!item.status},'PUT');await loadAPIKeys();keyStatus(t('keysSaved'));}catch{keyStatus(t('failed'),true);}finally{statusButton.disabled=false;}};
      remove.onclick=async()=>{if(!confirm(t('keysConfirmDelete')))return;remove.disabled=true;try{await api('/system/apikey/'+encodeURIComponent(item.id),undefined,'DELETE');await loadAPIKeys();keyStatus(t('keysDeleted'));}catch{keyStatus(t('failed'),true);}finally{remove.disabled=false;}};
      actions.append(copyAccess,copySecret,reveal,statusButton,remove);
      card.append(node('strong',t('keysAccess')),access,node('strong',t('keysSecret')),secret,meta,actions);list.append(card);
    }
  }catch{keyStatus(t('failed'),true);}
}
function variableStatus(message,error=false){$('variable-status').textContent=message;$('variable-status').classList.toggle('error',error);}
function addVariableKVRow(key='',value=''){
  const row=node('div',undefined,'variable-kv-row'),keyInput=node('input'),valueInput=node('input'),remove=node('button',t('variablesRemovePair'));
  keyInput.type='text';keyInput.maxLength=128;keyInput.value=key;keyInput.dataset.placeholder='variablesKey';keyInput.placeholder=t('variablesKey');keyInput.dataset.kvKey='';
  valueInput.type='text';valueInput.maxLength=500;valueInput.value=value;valueInput.dataset.placeholder='variablesValue';valueInput.placeholder=t('variablesValue');valueInput.dataset.kvValue='';
  keyInput.required=valueInput.required=true;remove.type='button';remove.dataset.i18n='variablesRemovePair';
  remove.onclick=()=>{if($('variable-kv-rows').children.length>1)row.remove();};
  row.append(keyInput,valueInput,remove);$('variable-kv-rows').append(row);
}
function toggleVariableValueEditor(){
  const kind=$('variable-type').value,kv=kind==='kv',range=kind==='number'||kind==='datetime';
  $('variable-values-label').hidden=kv||range;$('variable-values').hidden=kv||range;$('variable-values').required=!kv&&!range;
  $('variable-kv-editor').hidden=!kv;
  $('variable-range-editor').hidden=!range;
  for(const input of [$('variable-range-min'),$('variable-range-max')]){input.type=kind==='datetime'?'date':'number';input.required=range;}
  if(kv&&!$('variable-kv-rows').children.length)addVariableKVRow();
  for(const input of $('variable-kv-rows').querySelectorAll('input'))input.required=kv;
}
function resetVariableForm(){variableEditingID=null;$('variable-form').reset();$('variable-kv-rows').replaceChildren();toggleVariableValueEditor();$('variable-editor').querySelector('summary').textContent=t('variablesAdd');$('variable-editor').open=false;}
async function loadVariables(){
  if(!variablesVisible)return;
  const epoch=++variablesEpoch;
  try{
    const result=await api('/sys_variable/listPage/'+variablePage+'/20',{name:$('variable-search').value.trim()});
    if(!variablesVisible||epoch!==variablesEpoch)return;
    variableTotalPages=Math.max(1,result.total_pages||1);
    if(variablePage>variableTotalPages){variablePage=variableTotalPages;return loadVariables();}
    const list=$('variable-list');list.replaceChildren();
    for(const variable of result.items||[]){
      const article=node('article',undefined,'user-item'),detail=node('div');
      detail.append(node('strong',variable.name),node('small',t('variablesType')+': '+t(variable.var_type==='kv'?'variablesKV':variable.var_type==='number'?'variablesNumber':variable.var_type==='datetime'?'variablesDate':'variablesText')));
      detail.append(node('small',(variable.value||[]).map(value=>variable.var_type==='kv'?String(value.key)+': '+String(value.value):String(value)).join(variable.var_type==='number'||variable.var_type==='datetime'?' ~ ':', ')));
      const actions=node('div',undefined,'user-actions'),edit=node('button',t('edit')),remove=node('button',t('variablesDelete'));
      edit.type='button';remove.type='button';
      edit.onclick=()=>{variableEditingID=variable.id;$('variable-name').value=variable.name;$('variable-type').value=variable.var_type;
        $('variable-values').value='';$('variable-kv-rows').replaceChildren();
        toggleVariableValueEditor();
        if(variable.var_type==='kv'){$('variable-kv-rows').replaceChildren();for(const pair of variable.value||[])addVariableKVRow(pair.key,pair.value);}
        else if(variable.var_type==='number'||variable.var_type==='datetime'){
          $('variable-range-min').value=String((variable.value||[])[0]??'').slice(0,variable.var_type==='datetime'?10:undefined);$('variable-range-max').value=String((variable.value||[])[1]??'').slice(0,variable.var_type==='datetime'?10:undefined);
        }else $('variable-values').value=(variable.value||[]).map(value=>String(value)).join('\n');
        $('variable-editor').querySelector('summary').textContent=t('variablesEdit');$('variable-editor').open=true;$('variable-name').focus();};
      remove.onclick=async()=>{if(!window.confirm(t('variablesDeleteConfirm')))return;remove.disabled=true;
        try{await api('/sys_variable/delete',[variable.id]);await loadVariables();variableStatus(t('variablesDeleted'));}
        catch{variableStatus(t('failed'),true);remove.disabled=false;}};
      actions.append(edit,remove);article.append(detail,actions);list.append(article);
    }
    if(!result.items?.length)list.append(node('p',t('variablesEmpty'),'semantic-empty'));
    $('variable-count').textContent=variablePage+'/'+variableTotalPages+' · '+result.total+' '+t('items');
    $('variable-prev').disabled=variablePage<=1;$('variable-next').disabled=variablePage>=variableTotalPages;
    variableStatus('');
  }catch{if(variablesVisible&&epoch===variablesEpoch)variableStatus(t('failed'),true);}
}
async function showVariables(){
  if(controller||!isAdmin)return;
  dashboard.hide();assistants.hide();chatSettings.hide();hideUsers();hideModels();closeMenu();
  sourceVisible=false;sourceEpoch++;$('sources').hidden=true;$('sources-nav').classList.remove('active');
  semanticVisible=false;$('semantics').hidden=true;$('semantics-nav').classList.remove('active');
  $('welcome').hidden=true;$('conversation').hidden=true;$('composer-wrap').hidden=true;
  variablesVisible=true;$('variables').hidden=false;$('variables-nav').classList.add('active');
  resetVariableForm();await loadVariables();
}
function renderUserCreateVariables(){
  const container=$('user-create-variables'),workspace=$('users-workspace').value;
  container.replaceChildren();userCreateVariableEditor=null;userCreateVariableWorkspace=workspace;
  if(workspace!==$('account-workspace').value){
    container.append(node('p',t('usersVariableOtherWorkspace'),'user-variable-note'));return;
  }
  if(userVariableDefinitions===null){
    container.append(node('p',t('usersVariableReadFailed'),'user-variable-note'));return;
  }
  userCreateVariableEditor=setupUserVariableEditor({container,definitions:userVariableDefinitions,t,node});
}
async function loadUsers(){
  if(!usersVisible)return;
  const epoch=++usersEpoch,query=new URLSearchParams({keyword:$('users-search').value.trim()});
  $('users-status').textContent=t('reading');
  try{
    const selectedWorkspace=$('users-workspace').value;
    const [result,definitions]=await Promise.all([
      api('/user/pager/'+userPage+'/20?'+query),
      selectedWorkspace===$('account-workspace').value?api('/sys_variable/listAll',{}).catch(()=>null):Promise.resolve(null)
    ]);
    if(!usersVisible||epoch!==usersEpoch)return;
    userVariableDefinitions=Array.isArray(definitions)?definitions:null;
    if($('user-create').open&&(!userCreateVariableEditor||userCreateVariableWorkspace!==selectedWorkspace))renderUserCreateVariables();
    userTotalPages=Math.max(1,result.total_pages||0);
    if(userPage>userTotalPages){userPage=userTotalPages;return loadUsers();}
    const list=$('users-list');list.replaceChildren();
    for(const user of result.items||[]){
      const article=node('article',undefined,'user-item'),details=node('div');
      const workspace=$('users-workspace').value,member=(user.oid_list||[]).some(id=>String(id)===workspace);
      details.append(node('strong',user.name||user.account),node('small',user.account+(user.email?' · '+user.email:'')),node('small',t(user.status===1?'usersEnabled':'usersDisabled')+' · '+t(member?'usersMember':'usersNotMember')));
      const action=node('button',t(user.status===1?'usersDisable':'usersEnable'));action.type='button';
      action.onclick=async()=>{
        if(user.status===1&&!window.confirm(t('confirmDisableUser')))return;
        action.disabled=true;
        try{await api('/user/status',{id:user.id,status:user.status===1?0:1},'PATCH');await loadUsers();if(!$('users-status').classList.contains('error'))$('users-status').textContent=t('usersSaved');}
        catch{$('users-status').textContent=t('failed');$('users-status').classList.add('error');}
        finally{action.disabled=false;}
      };
      const membership=node('button',t(member?'usersRevoke':'usersGrant'));membership.type='button';membership.disabled=!workspace;
      membership.onclick=async()=>{
        if(member&&!window.confirm(t('confirmRevokeUser')))return;
        membership.disabled=true;
        try{await api('/system/workspace/uws',{uid_list:[user.id],oid:workspace},member?'DELETE':'POST');await loadUsers();if(!$('users-status').classList.contains('error'))$('users-status').textContent=t('usersMemberSaved');}
        catch{$('users-status').textContent=t('failed');$('users-status').classList.add('error');}
        finally{membership.disabled=false;}
      };
      const edit=node('button',t('usersEdit'));edit.type='button';
      edit.onclick=()=>{
        const existing=article.querySelector('.user-edit-form');if(existing){existing.remove();return;}
        const form=node('form',undefined,'user-edit-form'),nameLabel=node('label',t('usersName')),
          nameInput=node('input'),emailLabel=node('label',t('usersEmail')),emailInput=node('input');
        nameInput.value=user.name||'';nameInput.required=true;nameInput.maxLength=100;
        emailInput.value=user.email||'';emailInput.type='email';emailInput.maxLength=100;
        nameLabel.append(nameInput);emailLabel.append(emailInput);
        const variableBox=node('div',undefined,'user-variable-editor');
        let variableEditor=null;
        if(workspace!==$('account-workspace').value)variableBox.append(node('p',t('usersVariableOtherWorkspace'),'user-variable-note'));
        else if(!member)variableBox.append(node('p',t('usersVariableNeedsMembership'),'user-variable-note'));
        else if(userVariableDefinitions===null)variableBox.append(node('p',t('usersVariableReadFailed'),'user-variable-note'));
        else variableEditor=setupUserVariableEditor({container:variableBox,definitions:userVariableDefinitions,
          initial:user.system_variables||[],t,node});
        const save=node('button',t('save'));save.type='submit';save.className='primary';
        const cancel=node('button',t('formCancel'));cancel.type='button';cancel.onclick=()=>form.remove();
        form.append(nameLabel,emailLabel,variableBox,save,cancel);
        form.onsubmit=async event=>{
          event.preventDefault();save.disabled=true;
          try{await api('/user',{id:user.id,account:user.account,name:nameInput.value.trim(),email:emailInput.value.trim(),
            status:user.status,oid_list:user.oid_list||[],...(variableEditor?{system_variables:variableEditor.read()}:{})},'PUT');await loadUsers();
            $('users-status').textContent=t('usersUpdated');$('users-status').classList.remove('error');}
          catch(error){$('users-status').textContent=error.message===t('usersVariableInvalid')?error.message:t('failed');$('users-status').classList.add('error');save.disabled=false;}
        };
        article.append(form);nameInput.focus();
      };
      const reset=node('button',t('usersResetPassword'));reset.type='button';
      reset.onclick=()=>{
        const existing=article.querySelector('.user-reset-form');if(existing){existing.remove();return;}
        const form=node('form',undefined,'user-reset-form'),label=node('label',t('usersInitialPassword')),
          input=node('input');input.type='password';input.minLength=12;input.maxLength=72;input.required=true;input.autocomplete='new-password';
        label.append(input);form.append(node('p',t('usersResetNote')),label);
        const save=node('button',t('usersResetPassword'));save.type='submit';save.className='primary';
        const cancel=node('button',t('formCancel'));cancel.type='button';cancel.onclick=()=>form.remove();form.append(save,cancel);
        form.onsubmit=async event=>{
          event.preventDefault();save.disabled=true;
          try{await api('/user/pwd/'+encodeURIComponent(String(user.id)),{new_password:input.value},'PATCH');form.remove();
            $('users-status').textContent=t('usersPasswordReset');$('users-status').classList.remove('error');}
          catch{$('users-status').textContent=t('failed');$('users-status').classList.add('error');save.disabled=false;}
          finally{input.value='';}
        };
        article.append(form);input.focus();
      };
      const remove=node('button',t('usersDelete'));remove.type='button';
      remove.onclick=async()=>{
        if(!window.confirm(t('confirmDeleteUser')))return;
        remove.disabled=true;
        try{await api('/user/'+encodeURIComponent(String(user.id)),undefined,'DELETE');await loadUsers();
          $('users-status').textContent=t('usersDeleted');$('users-status').classList.remove('error');}
        catch{$('users-status').textContent=t('failed');$('users-status').classList.add('error');remove.disabled=false;}
      };
      const actions=node('div',undefined,'user-actions');actions.append(edit,reset,membership,action,remove);
      addDirectoryReview({article,actions,user,node,api,lang,active:()=>usersVisible&&epoch===usersEpoch,refresh:loadUsers,
        receipt:text=>{if(usersVisible&&!$('users-status').classList.contains('error'))$('users-status').textContent=text;}});
      article.append(details,actions);list.append(article);
    }
    if(!result.items?.length)list.append(node('p',t('usersEmpty'),'semantic-empty'));
    $('users-count').textContent=`${userPage}/${userTotalPages} · ${result.total} ${t(result.total===1?'usersCountOne':'usersCount')}`;
    $('users-prev').disabled=userPage<=1;$('users-next').disabled=userPage>=userTotalPages;
    $('users-status').textContent='';$('users-status').classList.remove('error');
  }catch{if(usersVisible&&epoch===usersEpoch){$('users-status').textContent=t('failed');$('users-status').classList.add('error');}}
}
async function showUsers(){
  if(controller||!isAdmin)return;
  dashboard.hide();assistants.hide();chatSettings.hide();hideVariables();hideModels();closeMenu();
  sourceVisible=false;sourceEpoch++;$('sources').hidden=true;$('sources-nav').classList.remove('active');
  semanticVisible=false;$('semantics').hidden=true;$('semantics-nav').classList.remove('active');
  $('welcome').hidden=true;$('conversation').hidden=true;$('composer-wrap').hidden=true;
  usersVisible=true;$('users').hidden=false;$('users-nav').classList.add('active');
  const epoch=++usersEpoch,previous=$('users-workspace').value;
  try{
    const workspaces=await api('/system/workspace');
    if(!usersVisible||epoch!==usersEpoch)return;
    $('users-workspace').replaceChildren();
    for(const workspace of workspaces){const option=node('option',workspace.name);option.value=String(workspace.id);$('users-workspace').append(option);}
    if(workspaces.some(workspace=>String(workspace.id)===previous))$('users-workspace').value=previous;
    $('workspace-edit-name').value=$('users-workspace').selectedOptions[0]?.textContent||'';
    $('workspace-delete').disabled=!$('users-workspace').value||$('users-workspace').value==='1';
    await loadUsers();
  }catch{$('users-status').textContent=t('failed');$('users-status').classList.add('error');}
}
function showQA(){
  dashboard.hide();
  assistants.hide();
  chatSettings.hide();
  hideUsers();
  hideVariables();
  hideModels();
  sourceVisible=false;sourceEpoch++;$('sources').hidden=true;$('sources-nav').classList.remove('active');
  semanticVisible=false;$('semantics').hidden=true;$('composer-wrap').hidden=false;
  $('semantics-nav').classList.remove('active');
  $('conversation').hidden=false;$('welcome').hidden=!!current;
}
async function showSemantics(){
  if(controller||$('semantics-nav').hidden)return;
  dashboard.hide();
  assistants.hide();
  chatSettings.hide();
  hideUsers();
  hideVariables();
  hideModels();
  sourceVisible=false;sourceEpoch++;$('sources').hidden=true;$('sources-nav').classList.remove('active');
  closeMenu();semanticVisible=true;$('welcome').hidden=true;$('conversation').hidden=true;$('composer-wrap').hidden=true;
  $('semantics').hidden=false;$('semantics-nav').classList.add('active');knowledge.enable();
  await loadSemantics();
}
async function loadRecommendationSettings(){
  const epoch=++recommendationEpoch,source=$('recommendation-source').value;
  recommendationRevision=null;recommendationItems=[];$('recommendation-questions').value='';
  if(!source){semanticStatus(t('sourceRequired'),true);return;}
  semanticStatus('');
  try{
    const result=await api('/agentsql/recommendations/'+encodeURIComponent(source));
    if(epoch!==recommendationEpoch||!semanticVisible||semanticKind!=='recommendations'||$('recommendation-source').value!==source)return;
    recommendationRevision=result.revision;recommendationItems=result.questions||[];
    $('recommendation-questions').value=recommendationItems.map(item=>item.question).join('\n');
  }catch{if(epoch===recommendationEpoch)semanticStatus(t('failed'),true);}
}
async function saveRecommendationSettings(event){
  event.preventDefault();
  const source=$('recommendation-source').value,revision=recommendationRevision,epoch=recommendationEpoch;
  if(!source||revision===null)return;
  const lines=$('recommendation-questions').value.split(/\r?\n/).map(value=>value.trim()).filter(Boolean);
  if(lines.length>20||lines.some(value=>value.length>500)){semanticStatus(t('recommendationInvalid'),true);return;}
  const button=$('recommendation-form').querySelector('button[type=submit]');button.disabled=true;
  try{
    const questions=lines.map((question,index)=>({...((recommendationItems[index]?.id)?{id:recommendationItems[index].id}:{}),question}));
    const result=await api('/agentsql/recommendations/'+encodeURIComponent(source),{revision,questions},'PUT');
    if(epoch!==recommendationEpoch||$('recommendation-source').value!==source||!semanticVisible||semanticKind!=='recommendations')return;
    recommendationRevision=result.revision;recommendationItems=result.questions||[];
    $('recommendation-questions').value=recommendationItems.map(item=>item.question).join('\n');
    semanticStatus(t('semanticSaved'));void loadSuggestions();
  }catch{semanticStatus(t('failed'),true);}finally{button.disabled=false;}
}
function sourceStatus(value,error=false){$('source-status').textContent=value;$('source-status').classList.toggle('error',error);}
function clearImportStage(){importStage=null;$('import-sheets').replaceChildren();$('import-save').hidden=true;}
function renderImportStage(sheets){
  const target=$('import-sheets');target.replaceChildren();
  for(const sheet of sheets){
    const section=node('section',undefined,'import-sheet');
    const label=node('label'),check=node('input');check.type='checkbox';check.checked=true;check.className='import-sheet-choice';
    label.append(check,document.createTextNode(' '+sheet.sheetName+' · '+sheet.rows+' '+t('importRows')));section.append(label);
    if(sheet.review)section.append(node('p',sheetCheck(sheet,lang),'file-hint'));
    const fields=node('div',undefined,'import-fields');
    for(const field of sheet.fields||[]){
      const item=node('label',undefined,'import-field'),select=node('select');select.dataset.fieldName=field.fieldName;
      for(const type of ['string','int','float','datetime']){const option=node('option',type);option.value=type;select.append(option);}
      select.value=field.fieldType;
      item.append(node('span',field.fieldName),select);fields.append(item);
    }
    section.append(fields);
    if(sheet.data?.length){const wrap=node('div',undefined,'table-wrap'),table=node('table'),head=node('thead'),headRow=node('tr');
      for(const field of sheet.fields||[])headRow.append(node('th',field.fieldName));head.append(headRow);table.append(head);
      const body=node('tbody');for(const row of sheet.data){const tr=node('tr');for(const field of sheet.fields||[])tr.append(node('td',String(row[field.fieldName]??'')));body.append(tr);}table.append(body);wrap.append(table);section.append(wrap);
    }
    target.append(section);
  }
  $('import-save').hidden=false;
}
const fileImportCopy={
  'zh-CN':{
    choose:'请先选择非空的 CSV 或 XLSX 文件，大小不超过 4 MiB。文件名过长时请缩短后重试。',
    invalid:'无法解析工作表。请检查文件格式和首行列名，列名不能为空或重复。每张表最多 32 列、1,000 行数据。',
    stage:'请重新预览当前文件，确认工作表、列名和字段类型。暂存有效期为 1 小时。',
    identity:'请以有权限的问数管理员账号重新登录后再导入。',
    gateway:'网关未能确认本次导入。请管理员核查当前账号的文件库绑定、读写授权和审计服务。',
    setup:'请点击“重新检测”，核对托管 PostgreSQL 绑定和网关状态，再请管理员检查托管库写入权限。',
    details:'请填写有效的数据源名称（最多 50 字，不能含斜杠），说明最多 512 字。',
    duplicate:'名称或导入状态冲突。请先核对数据源列表，重名时可修改名称后再确认。',
    expired:'这次导入的暂存已失效或已领取。请先核对数据源列表，确认未创建后再预览。',
    refresh:'已创建文件数据源，但刷新失败。请刷新列表核对，无需重复导入。',
    previewNetwork:'预览未完成，请检查网络和问数服务后重试。',
    saveNetwork:'未能确认保存结果。请先刷新数据源列表核对，避免重复导入。'
  },
  en:{
    choose:'Choose a nonempty CSV or XLSX file up to 4 MiB. Shorten long filenames before trying again.',
    invalid:'Check the file format and the first row. Column names must be unique and nonempty. Each sheet supports up to 32 columns and 1,000 data rows.',
    stage:'Preview the file again and check the sheets, column names and types. Previews expire after one hour.',
    identity:'Sign in again with a Q&A administrator account before importing.',
    gateway:'The gateway could not confirm the import. Ask your administrator to check the file binding, read and write permissions, and audit service.',
    setup:'Click Recheck to verify the PostgreSQL binding and gateway. Ask your administrator to check write access to managed storage.',
    details:'Enter a name with up to 50 characters and no slashes. Limit the description to 512 characters.',
    duplicate:'The name or import state conflicts with an existing entry. Check the datasource list and change the name if needed.',
    expired:'This import expired or has been claimed. Check the datasource list before previewing the file again.',
    refresh:'The file datasource was created. Refresh the list to confirm it without importing again.',
    previewNetwork:'Preview failed. Check the network and Q&A service and try again.',
    saveNetwork:'The save result could not be confirmed. Refresh the datasource list before importing again.'
  }
};
function fileImportHint(code){return (fileImportCopy[lang]||fileImportCopy.en)[code];}
function fileImportIssue(step,code){
  if(step==='refresh')return 'refresh';
  if(code===401)return 'identity';
  if(code===403)return 'gateway';
  if(step==='preview')return [400,413,422].includes(code)?'invalid':'previewNetwork';
  if(code===404)return 'expired';
  if(code===409)return step==='claim'?'duplicate':'stage';
  if(code===422)return step==='claim'?'details':'stage';
  if(code===503&&step==='publish')return 'setup';
  return 'saveNetwork';
}
function importFailure(step,error){
  const issue=step==='preview'&&error.status===422?error.fileIssue:'';
  const message=issue==='duplicate_header'?(lang==='en'?'Duplicate column name. Rename it and preview again.':'表头有重名列，请修改列名后重新预览。'):
    issue==='uneven_row'?(lang==='en'?'Row width differs from the header. Check the file and preview again.':'数据行列数与表头不一致，请修正后重新预览。'):
    fileImportHint(fileImportIssue(step,error.status));
  if(error.status===401&&!token)$('login-error').textContent=message;
  else if(step==='refresh')sourceStatus(message,true);
  else filePanel.message(message,true);
}
async function previewImport(){
  const file=$('import-file').files?.[0],button=$('import-preview');
  const ticket=filePanel.ticket();
  if(button.disabled||!filePanel.active(ticket)||!filePanel.mode())return;
  clearImportStage();
  if(!file?.size||file.size>4*1024*1024||!/\.(csv|xlsx)$/i.test(file.name)||new TextEncoder().encode(file.name).length>128){
    filePanel.message(fileImportHint('choose'),true);return;
  }
  const current=()=>filePanel.active(ticket)&&file===$('import-file').files?.[0];
  filePanel.lock(true);filePanel.message(t('sourceLoading'));
  try{
    const form=new FormData();form.append('file',file);
    const preview=await api('/datasource/parseExcel',form,'POST');
    if(!current())return;
    if(!preview?.filePath||!Array.isArray(preview.data)||!preview.data.length)throw new Error('preview');
    importStage={...preview,file,ticket};renderImportStage(importStage.data);
    if(!$('import-name').value.trim())$('import-name').value=file.name.replace(/\.(csv|xlsx)$/i,'').trim().slice(0,50).replace(/[\uD800-\uDBFF]$/,'');
    filePanel.message(t('importReady'));
  }catch(error){
    if(current()||(!token&&error.status===401))importFailure('preview',error);
  }finally{if(filePanel.active(ticket))filePanel.lock(false);}
}
async function saveImport(event){
  event.preventDefault();
  const owner=token,stage=importStage,button=$('import-save'),preview=$('import-preview');
  const ticket=filePanel.ticket(),mode=filePanel.mode();
  if(button.disabled||preview.disabled||!mode||!filePanel.active(ticket))return;
  if(!stage||stage.ticket!==ticket||stage.file!==$('import-file').files?.[0]){
    clearImportStage();filePanel.message(t('importFileChanged'),true);return;
  }
  const name=$('import-name').value.trim(),description=mode==='personal'?'':$('import-description').value.trim();
  if(!name||name.length>50||description.length>512||/[/\\\r\n\x00]/.test(name)||description.includes('\x00')){
    filePanel.message(fileImportHint('details'),true);return;
  }
  const sections=[...$('import-sheets').querySelectorAll('.import-sheet')];
  const sheets=sections.map((section,index)=>({section,sheet:stage.data[index]})).filter(item=>item.section.querySelector('.import-sheet-choice').checked).map(({section,sheet})=>({sheetName:sheet.sheetName,fields:[...section.querySelectorAll('select')].map(select=>({fieldName:select.dataset.fieldName,fieldType:select.value}))}));
  if(!sheets.length){filePanel.message(t('importNoSheets'),true);return;}
  if(filePanel.needsSetup()&&!await filePanel.initialize())return;
  const active=()=>filePanel.active(ticket)&&mode===filePanel.mode()&&stage===importStage;
  if(!active())return;
  filePanel.lock(true);
  if(mode==='personal'){
    filePanel.message(lang==='zh-CN'?'正在保存个人文件…':'Saving your file…');
    try{
      const file=await api('/agentsql/files/save',{filePath:stage.filePath,name,sheets});
      if(active())filePanel.saved(file,importReceipt(stage.data,sheets,lang));
    }catch(error){
      if(!active())return;
      if(error.status===409)filePanel.message(lang==='zh-CN'?'请检查名称是否重复或已达到 5 份文件的上限，重新检测后再试。':'Check for a duplicate name or the 5-file limit, then recheck.',true);
      else if(error.status===422)filePanel.message(lang==='zh-CN'?'请重新预览并检查字段类型，含小数的列请选择浮点数。':'Preview again and check field types. Choose float for fractional values.',true);
      else importFailure('personal',error);
    }finally{if(filePanel.active(ticket))filePanel.lock(false);}
    return;
  }
  filePanel.message(t('importWorking'));
  let step='publish';
  try{
    const filePath=stage.filePath;
    await api('/datasource/importToDb',{filePath,sheets});
    // Never claim a previous workspace's receipt under a new identity.
    if(!active())return;
    step='claim';
    await api('/agentsql/datasource/claim-import',{filePath,name,description});
    if(!active())return;
    step='refresh';
    clearImportStage();$('source-import-form').reset();$('source-import').open=false;
    if(!sourceVisible)return;
    await enter();
    if(owner!==token||!sourceVisible)return;
    void filePanel.load();
    $('source-search').value='';renderSourceList();renderAccessCheck();
    sourceStatus(t('importDone')+' '+importReceipt(stage.data,sheets,lang));
  }catch(error){
    if(active()||step==='refresh'&&owner===token&&sourceVisible||!token&&error.status===401)importFailure(step,error);
  }finally{if(filePanel.active(ticket))filePanel.lock(false);}
}

function renderSourceList(){
  const list=$('source-list');list.replaceChildren();
  const query=$('source-search').value.trim().toLocaleLowerCase();
  const matches=sourceList.filter(source=>String(source.name||'').toLocaleLowerCase().includes(query));
  for(const source of matches){
    const button=node('button',undefined,'source-card');button.type='button';
    button.classList.toggle('active',String(source.id)===String(selectedSource?.id));
    button.append(node('strong',source.name),node('small',source.type||''));
    button.onclick=()=>{void loadSource(source);};list.append(button);
  }
  if(!matches.length)list.append(node('p',t('sourceEmpty'),'semantic-empty'));
}
let deviceEpoch=0;
function clearDevices(){
  deviceEpoch++;$('device-sessions').replaceChildren();$('device-state').textContent='';
  $('device-load').disabled=false;
}
$('account-dialog').addEventListener('close',clearDevices);
async function loadDevices(){
  clearDevices();
  const epoch=deviceEpoch,owner=token,box=$('device-sessions'),status=$('device-state');
  const active=()=>epoch===deviceEpoch&&owner===token&&owner&&$('account-dialog').open;
  const failed=e=>{if(active()){clearDevices();status.textContent=t(e?.status===404?'deviceOther':'deviceRetry');}};
  $('device-load').disabled=true;
  try{
    const items=await api('/agentsql/me/devices');
    if(!active())return;
    if(!Array.isArray(items)||items.length>16)throw new Error();
    if(!items.length)status.textContent=t('deviceNone');
    for(const item of items){
      if(!/^[a-f0-9]{32}$/.test(item.id)||!Number.isSafeInteger(item.created))throw new Error();
      const line=node('div',undefined,'account-actions');
      const label=(item.platform==='ios'?'iOS':'Android')+' · '+item.id.slice(0,8)+' · '+new Date(item.created*1000).toLocaleString(lang);
      const action=node('button',t('deviceSignOut'),'quiet');
      action.type='button';
      action.onclick=async()=>{
        if(!active()||!confirm(t('deviceConfirm')+'\n'+label))return;
        action.disabled=true;
        try{
          const done=await api('/agentsql/me/devices/'+item.id,undefined,'DELETE');
          if(!active())return;
          if(done!==true)throw new Error();
          await loadDevices();
        }catch{failed();}
      };
      line.append(node('span',label),item.current?node('small',t('deviceCurrent')):action);box.append(line);
    }
  }catch(e){failed(e);}finally{if(active())$('device-load').disabled=false;}
}
$('device-load').onclick=loadDevices;
// The access check belongs to the source list, not the table preview.
// A later source selection must be able to check its own access right away.
let accessEpoch=0;
function renderAccessCheck(){
  const select=$('check-source'),action=$('check-access'),result=$('check-state');
  const epoch=++accessEpoch;
  select.replaceChildren();result.textContent='';
  for(const source of sourceList){
    const option=node('option',source.name);
    option.value=String(source.id);select.append(option);
  }
  if(selectedSource)select.value=String(selectedSource.id);
  select.hidden=action.hidden=sourceList.length===0;
  select.disabled=action.disabled=false;
  if(!sourceList.length)result.textContent=t('readyMissing');
  select.onchange=()=>{result.textContent='';};
  action.onclick=async()=>{
    if(!sourceVisible||epoch!==accessEpoch||!select.value)return;
    const id=select.value,owner=token;
    const active=()=>sourceVisible&&epoch===accessEpoch&&owner===token&&owner&&select.value===id;
    select.disabled=action.disabled=true;
    result.textContent=t('sourceLoading');
    try{
      const {state}=await api('/agentsql/access-status/'+encodeURIComponent(id));
      if(!active())return;
      result.textContent=t(state==='ready'?'readyBound':state==='denied'?'readyDenied':state==='unbound'?'readyMissing':'readyRetry');
      if(state==='ready'){
        const ask=node('button',t('askChecked'));
        ask.type='button';ask.className='quiet';ask.id='ask-checked';
        ask.onclick=()=>{
          if(!active()||controller||ask.parentNode!==result)return;
          const source=sourceList.find(s=>String(s.id)===id);
          if(!source){result.textContent=t('readyMissing');return;}
          const picker=$('datasource');
          const options=sourceList.map(s=>{
            const option=node('option',s.name+' · '+s.type);
            option.value=String(s.id);return option;
          });
          picker.replaceChildren(...options);
          picker.value=id;
          if(picker.value!==id){result.textContent=t('readyRetry');return;}
          $('new-chat').click();
        };
        result.append(document.createElement('br'),ask);
      }
    }catch{if(active())result.textContent=t('readyRetry');}
    finally{if(active())select.disabled=action.disabled=false;}
  };
}
Object.assign(copy['zh-CN'],{
  sourceAccessDenied:'当前账号没有访问权限，请核对工作空间、个人绑定和表列授权。',
  sourceMissing:'当前数据源或表已不可用。请刷新数据源列表并重新选择。',
  sourceUnavailable:'数据源服务暂时不可用，请稍后再试或请管理员检查网关。',
  sourceLimited:'访问过于频繁，请稍后重试。',
  sourceRefresh:'未能加载数据源列表，请检查网络并重新打开数据源页。',
  sourceMetadata:'未能加载表或字段，请刷新列表并检查数据源连接。',
  sourcePreviewError:'预览未完成，请核对选择的表和可查询字段后重试。',
  selectionRefresh:'选表已保存。请重新打开数据源页，核对最新清单。'
});
Object.assign(copy.en,{
  sourceAccessDenied:'Access denied. Check workspace membership, personal bindings, table and column grants.',
  sourceMissing:'The source or table is no longer available. Refresh the list and select it again.',
  sourceUnavailable:'The data source service is temporarily unavailable. Retry later or ask the administrator to check the gateway.',
  sourceLimited:'Too many requests. Try again later.',
  sourceRefresh:'The source list could not load. Check the network and reopen Data sources.',
  sourceMetadata:'Tables or fields could not load. Refresh the list and check the data source connection.',
  sourcePreviewError:'Preview failed. Check the selected table and visible fields, then retry.',
  selectionRefresh:'Table selection saved. Reopen Data sources to check the updated list.'
});
function sourceFailure(error,fallback){
  const key=({401:'sessionExpired',403:'sourceAccessDenied',404:'sourceMissing',429:'sourceLimited'})[error?.status];
  sourceStatus(t(key||(error?.status>=500?'sourceUnavailable':fallback)),true);
}
async function showSources(){
  if(controller)return;
  dashboard.hide();
  assistants.hide();
  chatSettings.hide();
  hideUsers();
  hideVariables();
  hideModels();
  closeMenu();semanticVisible=false;$('semantics').hidden=true;$('semantics-nav').classList.remove('active');
  sourceVisible=true;$('sources').hidden=false;$('sources-nav').classList.add('active');
  $('welcome').hidden=true;$('conversation').hidden=true;$('composer-wrap').hidden=true;
  // Drop previously rendered datasource content before refreshing authority.
  // A failed list request must not leave old rows or metadata in this page.
  ++accessEpoch;++sourceRelationEpoch;
  selectedSource=null;sourceList=[];$('source-detail').hidden=true;
  $('check-source').replaceChildren();$('check-source').hidden=$('check-access').hidden=true;$('check-state').textContent='';
  $('source-list').replaceChildren();$('source-tables').replaceChildren();
  $('source-fields').replaceChildren();$('source-preview').replaceChildren();
  $('source-remarks')?.remove();$('source-relations')?.remove();
  const epoch=++sourceEpoch;sourceStatus(t('sourceLoading'));
  if(isAdmin)void filePanel.load();
  const owner=token;
  try{
    const available=await api('/datasource/list');
    if(!sourceVisible||epoch!==sourceEpoch||!owner||owner!==token)return false;
    if(!Array.isArray(available))throw new Error('sources');
    sourceList=available;
    renderSourceList();renderAccessCheck();sourceStatus('');
    return true;
  }catch(error){
    if(sourceVisible&&epoch===sourceEpoch&&owner===token)sourceFailure(error,'sourceRefresh');
    return false;
  }
}
async function showDashboards(){
  if(controller)return;
  assistants.hide();
  chatSettings.hide();
  hideUsers();
  hideVariables();
  hideModels();
  closeMenu();sourceVisible=false;sourceEpoch++;semanticVisible=false;
  $('sources').hidden=true;$('sources-nav').classList.remove('active');
  $('semantics').hidden=true;$('semantics-nav').classList.remove('active');
  $('welcome').hidden=true;$('conversation').hidden=true;$('composer-wrap').hidden=true;
  await dashboard.show();
}
document.addEventListener('agentsql:show-assistants',()=>{
  dashboard.hide();chatSettings.hide();hideUsers();hideVariables();hideModels();closeMenu();sourceVisible=false;sourceEpoch++;semanticVisible=false;
  $('sources').hidden=true;$('sources-nav').classList.remove('active');
  $('semantics').hidden=true;$('semantics-nav').classList.remove('active');
  $('welcome').hidden=true;$('conversation').hidden=true;$('composer-wrap').hidden=true;
});
document.addEventListener('agentsql:show-chat-settings',()=>{
  dashboard.hide();assistants.hide();hideUsers();hideVariables();hideModels();closeMenu();sourceVisible=false;sourceEpoch++;semanticVisible=false;
  $('sources').hidden=true;$('sources-nav').classList.remove('active');
  $('semantics').hidden=true;$('semantics-nav').classList.remove('active');
  $('welcome').hidden=true;$('conversation').hidden=true;$('composer-wrap').hidden=true;
});
async function loadSource(source,restoreTableID=null){
  if(!sourceVisible||!sourceList.includes(source)||!token)return;
  selectedSource=source;
  const owner=token,epoch=++sourceEpoch,relationEpoch=++sourceRelationEpoch;
  const active=()=>sourceVisible&&owner===token&&selectedSource===source&&epoch===sourceEpoch;
  renderSourceList();renderAccessCheck();sourceStatus(t('sourceLoading'));
  $('source-name').textContent=source.name;$('source-description').textContent=source.description||'';
  $('source-delete').hidden=true;
  $('source-select').hidden=true;$('source-select-form').hidden=true;
  $('source-detail').hidden=false;$('source-tables').replaceChildren();$('source-fields').replaceChildren();$('source-preview').replaceChildren();
  $('source-remarks')?.remove();$('source-relations')?.remove();
  let managed=false;
  if(isAdmin&&source.type==='excel'){
    try{await api('/agentsql/datasource/fileTables/'+encodeURIComponent(String(source.id)));
      if(!sourceVisible||epoch!==sourceEpoch||String(selectedSource?.id)!==String(source.id))return;
      managed=true;$('source-select').hidden=false;$('source-delete').hidden=false;
      $('source-delete').textContent=t('deleteSource');
    }catch{ /* A nonmanaged Excel datasource has no managed-file editor. */ }
  }
  if(isAdmin&&(source.type==='pg'||source.type==='mysql')){
    $('source-delete').hidden=false;$('source-delete').textContent=t('removeDatabaseSource');
    try{await api('/agentsql/datasource/databaseTables/'+encodeURIComponent(String(source.id)));
      if(!sourceVisible||epoch!==sourceEpoch||String(selectedSource?.id)!==String(source.id))return;
      $('source-select').hidden=false;
    }catch{ /* An unavailable gateway does not expose an editable table set. */ }
  }
  try{
    if(!active())return;
    const tables=await api('/datasource/tableList/'+encodeURIComponent(String(source.id)),{},'POST');
    if(!active())return;
    if(managed)renderSourceRemarkTools(source);
    for(const table of tables){
      const group=node('div',undefined,'source-table-group');
      const button=node('button',table.table_name,'source-table');button.type='button';
      button.dataset.tableId=String(table.id);
      button.title=table.custom_comment||table.table_name;
      button.onclick=()=>{void loadSourceTable(source,table);};group.append(button);
      if(managed||(isAdmin&&(source.type==='pg'||source.type==='mysql'))){const edit=node('button',t('sourceRemarkTable'),'source-remark-edit');edit.type='button';
        edit.setAttribute('aria-label',t('sourceRemarkTable')+' '+table.table_name);
        edit.onclick=()=>{void saveSourceRemark(source,table,null,edit);};group.append(edit);
        const toggle=node('button',t(table.checked?'sourceTableDisable':'sourceTableEnable'),'source-remark-edit');toggle.type='button';
        toggle.setAttribute('aria-label',t(table.checked?'sourceTableDisable':'sourceTableEnable')+' '+table.table_name);
        toggle.onclick=()=>{void toggleSourceTable(source,table,toggle);};group.append(toggle);}
      if(!table.checked)group.append(node('small',t('sourceTableDisabled')));
      if(table.custom_comment)group.append(node('small',table.custom_comment));
      $('source-tables').append(group);
    }
    if(!tables.length)$('source-tables').append(node('p',t('tableEmpty'),'semantic-empty'));
    sourceStatus('');
    if(isAdmin&&(managed||source.type==='pg'||source.type==='mysql')){
      const relations=await renderSourceRelations({source,tables,api,t,node,
        valid:()=>sourceVisible&&relationEpoch===sourceRelationEpoch&&String(selectedSource?.id)===String(source.id)});
      if(sourceVisible&&relationEpoch===sourceRelationEpoch&&String(selectedSource?.id)===String(source.id))$('source-tables').before(relations);
    }
    if(active()&&restoreTableID!==null){const restored=tables.find(table=>String(table.id)===String(restoreTableID));
      if(restored)await loadSourceTable(source,restored);}
  }catch(error){if(active())sourceFailure(error,'sourceMetadata');}
}
function validSourceRemark(value){return [...value].length<=500&&!/[\u0000-\u001f\u007f-\u009f]/u.test(value);}
async function saveSourceRemark(source,table,field,button){
  if(!sourceVisible||!isAdmin||String(selectedSource?.id)!==String(source.id))return;
  const old=field?field.custom_comment:table.custom_comment;
  const value=window.prompt(t('sourceRemarkPrompt'),old||'');
  if(value===null)return;
  if(!validSourceRemark(value)){sourceStatus(t('failed'),true);return;}
  button.disabled=true;
  try{
    const path=field?'/datasource/editField':'/datasource/editTable';
    await api(path,{...(field||table),custom_comment:value},'POST');
    if(!sourceVisible||String(selectedSource?.id)!==String(source.id))return;
    await loadSource(source,table.id);
    sourceStatus(t('sourceRemarkSaved'));
  }catch{sourceStatus(t('failed'),true);}finally{button.disabled=false;}
}
async function toggleSourceField(source,table,field,button){
  if(!sourceVisible||!isAdmin||String(selectedSource?.id)!==String(source.id))return;
  button.disabled=true;
  try{
    await api('/datasource/editField',{...field,checked:!field.checked},'POST');
    if(!sourceVisible||String(selectedSource?.id)!==String(source.id))return;
    await loadSource(source,table.id);
    sourceStatus(t('sourceFieldSaved'));
  }catch{sourceStatus(t('failed'),true);}finally{button.disabled=false;}
}
async function toggleSourceTable(source,table,button){
  if(!sourceVisible||!isAdmin||String(selectedSource?.id)!==String(source.id))return;
  button.disabled=true;
  try{
    await api('/datasource/editTable',{...table,checked:!table.checked},'POST');
    if(!sourceVisible||String(selectedSource?.id)!==String(source.id))return;
    await loadSource(source,table.id);
    sourceStatus(t('sourceTableSaved'));
  }catch{sourceStatus(t('failed'),true);}finally{button.disabled=false;}
}
async function downloadSourceRemarks(source,template,button){
  button.disabled=true;
  try{
    const response=await fetch(apiRoot+'/datasource/exportDsSchema/'+encodeURIComponent(template?'0':String(source.id)),{headers:{'X-SQLBOT-TOKEN':'Bearer '+token}});
    if(!response.ok||!response.headers.get('Content-Type')?.includes('spreadsheetml.sheet'))throw new Error('remark export');
    const blob=await response.blob(),url=URL.createObjectURL(blob),link=document.createElement('a');
    link.href=url;link.download=template?'agentsql-remark-template.xlsx':'agentsql-remarks-'+String(source.id)+'.xlsx';
    document.body.append(link);link.click();link.remove();setTimeout(()=>URL.revokeObjectURL(url),30000);
    sourceStatus(t('sourceRemarkExported'));
  }catch{sourceStatus(t('failed'),true);}finally{button.disabled=false;}
}
function renderSourceRemarkTools(source){
  const tools=node('section',undefined,'source-remarks');tools.id='source-remarks';
  tools.append(node('strong',t('sourceRemarks')));
  for(const [key,template] of [['sourceRemarkExport',false],['sourceRemarkTemplate',true]]){
    const button=node('button',t(key));button.type='button';
    button.onclick=()=>{void downloadSourceRemarks(source,template,button);};tools.append(button);
  }
  const form=node('form',undefined,'source-remark-import'),label=node('label',t('sourceRemarkChoose')),file=node('input'),submit=node('button',t('sourceRemarkImport'));
  file.type='file';file.accept='.xlsx';file.required=true;label.append(file);submit.type='submit';
  form.append(label,submit);form.onsubmit=async event=>{
    event.preventDefault();const selected=file.files?.[0];
    if(!selected||selected.size>4*1024*1024){sourceStatus(t('failed'),true);return;}
    submit.disabled=true;
    try{const body=new FormData();body.append('file',selected);
      const response=await fetch(apiRoot+'/datasource/uploadDsSchema/'+encodeURIComponent(String(source.id)),{method:'POST',headers:{'X-SQLBOT-TOKEN':'Bearer '+token},body});
      if(!response.ok)throw new Error('remark import');
      const envelope=await response.json();if(envelope.code!==0)throw new Error('remark import');
      if(!sourceVisible||String(selectedSource?.id)!==String(source.id))return;
      const active=$('source-tables').querySelector('.source-table.active')?.dataset.tableId;
      await loadSource(source,active||null);sourceStatus(t('sourceRemarkImported'));
    }catch{sourceStatus(t('failed'),true);}finally{submit.disabled=false;}
  };
  tools.append(form);$('source-select-form').after(tools);
}
async function openTableChoices(){
  const source=selectedSource;if(!sourceVisible||!isAdmin||!['excel','pg','mysql'].includes(source?.type))return;
  if(!$('source-select-form').hidden){$('source-select-form').hidden=true;return;}
  const epoch=sourceEpoch,button=$('source-select');button.disabled=true;sourceStatus(t('sourceLoading'));
  try{
    const path=source.type==='excel'?'fileTables':'databaseTables';
    const tables=await api('/agentsql/datasource/'+path+'/'+encodeURIComponent(String(source.id)));
    if(!sourceVisible||epoch!==sourceEpoch||String(selectedSource?.id)!==String(source.id))return;
    const list=$('source-select-list');list.replaceChildren();
    for(const table of tables){
      const label=node('label'),input=node('input');input.type='checkbox';input.value=table.table_name;input.checked=!!table.checked;
      label.append(input,node('span',table.table_name));list.append(label);
    }
    $('source-select-form').hidden=false;sourceStatus('');
  }catch{if(sourceVisible&&epoch===sourceEpoch)sourceStatus(t('failed'),true);}
  finally{button.disabled=false;}
}
async function saveTableChoices(event){
  event.preventDefault();const source=selectedSource;if(!sourceVisible||!isAdmin||!['excel','pg','mysql'].includes(source?.type))return;
  const owner=token,epoch=sourceEpoch;
  const active=()=>sourceVisible&&owner===token&&epoch===sourceEpoch&&selectedSource===source;
  let saved=false;
  const button=$('source-select-save');button.disabled=true;
  const tables=[...$('source-select-list').querySelectorAll('input[type=checkbox]:checked')].map(input=>({table_name:input.value,table_comment:''}));
  try{
    await api('/datasource/chooseTables/'+encodeURIComponent(String(source.id)),tables,'POST');
    if(!active())return;
    saved=true;
    const available=await api('/datasource/list');
    if(!active())return;
    if(!Array.isArray(available))throw new Error('sources');
    sourceList=available;
    const refreshed=sourceList.find(item=>String(item.id)===String(source.id));
    if(!refreshed){await showSources();return;}
    await loadSource(refreshed);
    if(sourceVisible&&owner===token&&selectedSource===refreshed&&epoch+1===sourceEpoch&&!$('source-status').classList.contains('error'))sourceStatus(t('sourceSelectionSaved'));
  }catch(error){
    if(active()){
      if(saved){$('source-detail').hidden=true;sourceStatus(t('selectionRefresh'),true);}
      else sourceFailure(error,'sourceMetadata');
    }
  }finally{button.disabled=false;}
}
Object.assign(copy['zh-CN'],{
  sourceRemovalTarget:'本次操作的数据源',
  sourceRemovalPending:'正在处理，请勿重复提交。',
  sourceRemovalDenied:'未能确认移除权限。请核对工作空间管理员身份，并请管理员检查网关绑定和审计状态。',
  sourceRemovalMissing:'数据源可能已改名、已移除或不可见。请重新打开数据源页核对名称。',
  sourceRemovalConflict:'数据源状态已发生变化。请刷新列表，检查引用关系和当前状态后再操作。',
  sourceRemovalUnknown:'操作结果未确认。请先刷新列表并核对网关和审计记录，勿直接重复提交。',
  sourceRemovalRefresh:'操作已完成，但列表未能核实。请重新打开数据源页核对，勿重复提交。'
});
Object.assign(copy.en,{
  sourceRemovalTarget:'Selected data source',
  sourceRemovalPending:'Processing. Do not submit again.',
  sourceRemovalDenied:'Removal could not be authorized. Verify workspace admin access and have an administrator check the gateway binding and audit status.',
  sourceRemovalMissing:'The source may have been renamed, removed or hidden. Reopen Data sources and verify its name.',
  sourceRemovalConflict:'The source changed. Refresh the list and review dependencies and status before proceeding.',
  sourceRemovalUnknown:'Outcome unknown. Refresh the list and check the gateway and audit records before retrying.',
  sourceRemovalRefresh:'Operation completed, but the list could not be verified. Reopen Data sources to check it. Do not submit again.'
});
async function deleteSelectedSource(){
  const source=selectedSource,button=$('source-delete'),owner=token,epoch=sourceEpoch;
  const active=()=>sourceVisible&&owner===token&&selectedSource===source&&epoch===sourceEpoch;
  if(!owner||!isAdmin||!active()||button.hidden||button.disabled||!['excel','pg','mysql'].includes(source?.type))return;
  const file=source.type==='excel',id=String(source.id);
  if(!window.confirm(t('sourceRemovalTarget')+' · '+source.name+'\n\n'+t(file?'deleteSourcePrompt':'removeDatabasePrompt')))return;
  button.disabled=true;sourceStatus(t('sourceRemovalPending'));
  let removed=false,expectedEpoch=epoch;
  try{
    await api('/datasource/delete/'+encodeURIComponent(id)+'/'+encodeURIComponent(source.name),{},'POST');
    if(owner!==token)return;
    removed=true;
    // A failed refresh must not leave the confirmed deletion available for a second submission.
    const discard=()=>{
      sourceList=sourceList.filter(item=>String(item.id)!==id);
      for(const name of ['datasource','term-sources','example-source','recommendation-source','check-source']){
        for(const option of Array.from($(name).options))if(option.value===id)option.remove();
      }
      assistants.setSources(sourceList);
      if(sourceVisible)renderSourceList();
    };
    discard();
    if(!active())return;
    selectedSource=null;$('source-detail').hidden=true;button.hidden=true;
    await enter();
    if(owner!==token||!sourceVisible||sourceEpoch!==epoch)return;
    if(sourceList.some(item=>String(item.id)===id))discard();
    expectedEpoch=epoch+1;
    const refreshed=await showSources();
    if(owner!==token||!sourceVisible||sourceEpoch!==expectedEpoch)return;
    if(!refreshed||sourceList.some(item=>String(item.id)===id)){
      discard();sourceStatus(t('sourceRemovalRefresh'),true);
    }else sourceStatus(t(file?'sourceDeleted':'databaseSourceRemoved'));
  }catch(error){
    if(owner!==token||!sourceVisible||sourceEpoch!==expectedEpoch)return;
    const failure={403:'sourceRemovalDenied',404:'sourceRemovalMissing',409:'sourceRemovalConflict'}[error.status];
    sourceStatus(t(removed?'sourceRemovalRefresh':failure||'sourceRemovalUnknown'),true);
  }finally{button.disabled=false;}
}
function previewFreshness(result,language){
  const info=result?.preview_cache;
  if(!info||!Number.isSafeInteger(result.audit_id)||result.audit_id<=0)return '';
  const {state,stored_at:at,age_ms:age,ttl_seconds:ttl}=info;
  if(!['miss','hit'].includes(state)||!Number.isInteger(ttl)||ttl<1||ttl>60||
    !Number.isInteger(age)||age<0||age>=ttl*1000||typeof at!=='string'||
    !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/.test(at)||!Number.isFinite(Date.parse(at)))return '';
  const utc=new Date(at).toISOString().slice(0,19).replace('T',' ')+' UTC';
  if(language==='en'){
    const label=state==='hit'?'Cached preview':'Fresh preview';
    return label+' · '+utc+' · Age at gateway check '+age+' ms · Cache lifetime '+ttl+' s';
  }
  return (state==='hit'?'复用预览':'新查预览')+' · '+utc+' · 网关复核时已缓存 '+age+' 毫秒 · 有效期 '+ttl+' 秒';
}
function renderPreview(result){
  const target=$('source-preview');target.replaceChildren();target.append(node('h3',t('previewTitle')));
  const note=previewFreshness(result,lang);
  if(note)target.append(node('p',note,'preview-freshness'));
  if(!result.data?.length){target.append(node('p',t('previewEmpty'),'semantic-empty'));return;}
  const wrap=node('div',undefined,'table-wrap'),table=node('table'),head=node('thead'),heading=node('tr');
  for(const field of result.fields||[])heading.append(node('th',field));head.append(heading);table.append(head);
  const body=node('tbody');for(const item of result.data){const row=node('tr');
    for(const field of result.fields||[])row.append(node('td',item[field]===null?'—':String(item[field]??'')));
    body.append(row);
  }table.append(body);wrap.append(table);target.append(wrap);
}
async function loadSourceTable(source,table){
  if(!sourceVisible||selectedSource!==source||!token)return;
  const owner=token,epoch=++sourceEpoch;
  const active=()=>sourceVisible&&epoch===sourceEpoch&&owner===token&&selectedSource===source;
  let fallback='sourceMetadata';
  sourceStatus(t('sourceLoading'));
  $('source-fields').replaceChildren();$('source-preview').replaceChildren();
  for(const button of $('source-tables').querySelectorAll('.source-table'))button.classList.toggle('active',button.dataset.tableId===String(table.id));
  try{
    const id=encodeURIComponent(String(source.id)),tableID=encodeURIComponent(String(table.id));
    const fields=await api('/datasource/fieldList/'+id+'/'+tableID,{fieldName:''},'POST');
    if(!active())return;
    for(const field of fields){const row=node('div',undefined,'source-field');row.append(node('strong',field.field_name),node('small',field.field_type));
      if(field.custom_comment)row.append(node('small',field.custom_comment));
      if(!field.checked)row.append(node('small',t('sourceFieldDisabled')));
      if(isAdmin&&((source.type==='excel'&&$('source-remarks'))||source.type==='pg'||source.type==='mysql')){const edit=node('button',t('sourceRemarkField'),'source-remark-edit');edit.type='button';edit.setAttribute('aria-label',t('sourceRemarkField')+' '+field.field_name);
        edit.onclick=()=>{void saveSourceRemark(source,table,field,edit);};row.append(edit);
        const toggle=node('button',t(field.checked?'sourceFieldDisable':'sourceFieldEnable'),'source-remark-edit');toggle.type='button';
        toggle.setAttribute('aria-label',t(field.checked?'sourceFieldDisable':'sourceFieldEnable')+' '+field.field_name);
        toggle.onclick=()=>{void toggleSourceField(source,table,field,toggle);};row.append(toggle);}
      $('source-fields').append(row);}
    if(!fields.length)$('source-fields').append(node('p',t('fieldEmpty'),'semantic-empty'));
    if(!table.checked){renderPreview({fields:[],data:[]});sourceStatus(t('sourceTableDisabled'));return;}
    if(fields.length&&fields.every(field=>!field.checked)){renderPreview({fields:[],data:[]});sourceStatus('');return;}
    fallback='sourcePreviewError';
    const result=await api('/datasource/previewData/'+id,{table:{id:String(table.id),table_name:table.table_name}},'POST');
    if(!active())return;
    renderPreview(result);sourceStatus('');
  }catch(error){if(active())sourceFailure(error,fallback);}
}
function semanticAction(label,callback){const button=node('button',label);button.type='button';button.onclick=callback;return button;}
function openSemanticForm(item=null){
  if(semanticKind==='metrics'){void metrics.open(item,sourceList);return;}
  if(semanticKind==='examples'&&!sourceList.length){semanticStatus(t('sourceRequired'),true);return;}
  const form=$('semantic-form');form.reset();semanticEditing=item?.id||null;
  $('term-fields').hidden=semanticKind!=='terms';$('example-fields').hidden=semanticKind!=='examples';
  $('semantic-form-title').textContent=t(semanticKind==='terms'?(item?'editTerm':'newTerm'):(item?'editExample':'newExample'));
  $('semantic-enabled').checked=item?item.enabled:true;
  if(item&&semanticKind==='terms'){
    $('term-word').value=item.word;$('term-description').value=item.description;
    $('term-aliases').value=(item.other_words||[]).join(', ');
    for(const option of $('term-sources').options)option.selected=(item.datasource_ids||[]).includes(option.value);
  }
  if(item&&semanticKind==='examples'){
    $('example-question').value=item.question;$('example-sql').value=item.description;
    $('example-source').value=item.datasource;
  }
  form.hidden=false;form.scrollIntoView({block:'nearest'});
  (semanticKind==='terms'?$('term-word'):$('example-question')).focus();
}
function renderSemanticItem(item){
  const article=node('article',undefined,'semantic-item');
  if(semanticKind==='metrics'){
    const name=sourceList.find(source=>String(source.id)===item.datasource)?.name||item.datasource;
    article.append(node('h2',item.name),node('small',name+' · '+(item.active_version?'v'+item.active_version:t('metricDraft'))),
      semanticAction(t('edit'),()=>openSemanticForm(item)));
    return article;
  }
  const head=node('header');head.append(node('h2',semanticKind==='terms'?item.word:item.question));article.append(head);
  article.append(node(semanticKind==='terms'?'p':'pre',item.description,semanticKind==='terms'?'':'semantic-sql'));
  if(semanticKind==='terms'&&(item.other_words||[]).length)article.append(node('small',item.other_words.join(' · ')));
  if(semanticKind==='examples')article.append(node('small',item.datasource_name||item.datasource));
  article.append(node('small',' · '+t(item.enabled?'enabled':'disabled')));
  const actions=node('div',undefined,'semantic-actions');
  actions.append(semanticAction(t('edit'),()=>openSemanticForm(item)));
  actions.append(semanticAction(t(item.enabled?'disable':'enable'),async()=>{
    try{await api('/agentsql/'+semanticKind+'/'+encodeURIComponent(item.id)+'/enabled',{enabled:!item.enabled});await loadSemantics();}
    catch{semanticStatus(t('failed'),true);}
  }));
  actions.append(semanticAction(t('remove'),async()=>{
    if(!window.confirm(t('confirmDelete')))return;
    try{await api('/agentsql/'+semanticKind+'/'+encodeURIComponent(item.id),undefined,'DELETE');semanticStatus(t('semanticDeleted'));await loadSemantics();}
    catch{semanticStatus(t('failed'),true);}
  }));
  article.append(actions);return article;
}
async function loadSemantics(){
  if(!semanticVisible)return;
  $('semantic-terms').classList.toggle('active',semanticKind==='terms');
  $('semantic-examples').classList.toggle('active',semanticKind==='examples');
  $('semantic-metrics').classList.toggle('active',semanticKind==='metrics');
  $('semantic-recommendations').classList.toggle('active',semanticKind==='recommendations');
  const recommendations=semanticKind==='recommendations';
  $('semantic-add').hidden=recommendations;$('semantic-search-form').hidden=recommendations;
  $('semantic-list').hidden=recommendations;$('semantic-prev').parentElement.hidden=recommendations;
  $('recommendation-form').hidden=!recommendations;
  if(recommendations){await loadRecommendationSettings();return;}
  recommendationEpoch++;
  try{
    const query=new URLSearchParams({page:String(semanticPage),size:'20',q:$('semantic-search').value.trim()});
    const result=await api('/agentsql/'+semanticKind+'?'+query);
    semanticTotalPages=result.total_pages;
    if(semanticPage>semanticTotalPages&&semanticTotalPages>0){semanticPage=semanticTotalPages;return loadSemantics();}
    const list=$('semantic-list');list.replaceChildren();
    for(const item of result.data||[])list.append(renderSemanticItem(item));
    if(!result.data?.length)list.append(node('p',t('noSemantic'),'semantic-empty'));
    $('semantic-count').textContent=`${semanticPage}/${Math.max(1,semanticTotalPages)} · ${result.total_count} ${t('items')}`;
    $('semantic-prev').disabled=semanticPage<=1;$('semantic-next').disabled=semanticPage>=semanticTotalPages;
  }catch{semanticStatus(t('failed'),true);}
}
async function saveSemantic(event){
  event.preventDefault();
  const save=$('semantic-form').querySelector('button[type=submit]');save.disabled=true;
  try{
    let input;
    if(semanticKind==='terms'){
      input={word:$('term-word').value.trim(),description:$('term-description').value.trim(),
        other_words:$('term-aliases').value.split(',').map(value=>value.trim()).filter(Boolean),
        datasource_ids:[...$('term-sources').selectedOptions].map(option=>option.value),enabled:$('semantic-enabled').checked};
      if(!input.word)throw new Error('term');
    }else{
      input={question:$('example-question').value.trim(),description:$('example-sql').value.trim(),
        datasource:$('example-source').value,enabled:$('semantic-enabled').checked};
      if(!input.question||!input.description||!input.datasource)throw new Error('example');
    }
    if(semanticEditing)input.id=semanticEditing;
    await api('/agentsql/'+semanticKind,input,'PUT');
    hideSemanticForm();semanticStatus(t('semanticSaved'));await loadSemantics();
  }catch{semanticStatus(t('failed'),true);}finally{save.disabled=false;}
}
function closeMenu(){document.documentElement.dataset.menu='closed';$('menu').setAttribute('aria-expanded','false');}
$('menu').onclick=()=>{const visible=document.documentElement.dataset.menu!=='open';document.documentElement.dataset.menu=visible?'open':'closed';$('menu').setAttribute('aria-expanded',String(visible));};
document.addEventListener('keydown',event=>{if(event.key==='Escape')closeMenu();});
async function open(id){
  if(controller)return;
  closeMenu();showQA();const epoch=clearConversation(),requestToken=token;conversationTarget=String(id);status(t('reading'));
  try{
    const chat=await api('/chat/'+encodeURIComponent(id)+'/with_data');
    if(epoch!==conversationEpoch||token!==requestToken)return;
    $('datasource').value=String(chat.datasource);$('datasource').disabled=true;
    const bound=await knowledge.load(chat.knowledge_id||'',true);
    if(epoch!==conversationEpoch||token!==requestToken)return;
    if(!bound)throw new Error('library');
    current=String(chat.id);
    void loadSuggestions();show(chat);await history();
    if(epoch===conversationEpoch)status('');
  }catch(error){
    if(epoch===conversationEpoch){
      refreshAccess();
      status(error.status===404||error.message==='library'?knowledge.reject():t('failed'),true);
    }
  }
}
function loginFailure(reason){
  preflight.clear();
  dashboard.setActor(null);
  token='';saveSession('');enterprise.hide();enterprise.setAdmin(false);isAdmin=false;sourceList=[];historyEpoch++;historyItems=[];
  $('workspace').hidden=true;$('login').hidden=false;$('login-tools').hidden=false;
  $('login-error').textContent=t(reason);
}
async function startWorkspace(restored){
  const button=$('login-form').querySelector('button');
  if(button.disabled)return;
  button.disabled=true;$('login-error').textContent='';
  try{
    if(!restored){
      let reply;
      try{
        reply=await api('/agentsql/login',{username:$('username').value,password:$('password').value});
      }catch(err){
        return loginFailure(err?.status===429?'loginBusy':'loginFailed');
      }
      const problem=loginIssue(reply);
      if(problem)return loginFailure(problem);
      token=reply.access_token;
    }
    await enter(true);
  }catch(err){
    if(!$('workspace').hidden&&token){status(t('failed'),true);return;}
    loginFailure(err?.message==='session-storage'?'sessionBlocked':workspaceIssue(err));
  }finally{button.disabled=false;$('password').value='';}
}
$('login-form').onsubmit=event=>{event.preventDefault();void startWorkspace(false);};
$('logout').onclick=async()=>{filePanel.clear();dashboard.setActor(null);keyMetricSessionReady=false;enterprise.hide();enterprise.setAdmin(false);controller?.abort();clearConversation();suggestionEpoch++;try{await api('/login/logout',{});}finally{token='';saveSession('');location.reload();}};
$('account-settings').onclick=()=>{$('account-form').reset();$('account-status').textContent='';$('account-dialog').showModal();};
$('account-keys').onclick=()=>{keyStatus('');$('key-dialog').showModal();void loadAPIKeys();};
$('key-close').onclick=()=>$('key-dialog').close();
$('key-create').onclick=async()=>{const button=$('key-create');button.disabled=true;try{await api('/system/apikey',{});await loadAPIKeys();keyStatus(t('keysCreated'));}catch{keyStatus(t('failed'),true);}finally{if($('key-list').children.length<5)button.disabled=false;}};
$('account-workspace').onchange=async event=>{
  const select=event.target,target=select.value;
  if(!target)return;
  filePanel.clear();dashboard.setActor(null);keyMetricSessionReady=false;knowledge.hide();if(enterprise.visible())showQA();
  select.disabled=true;controller?.abort();clearConversation();status(t('workspaceSwitching'));
  try{
    await api('/user/ws/'+encodeURIComponent(target),undefined,'PUT');
    location.reload();
  }catch{
    try{const user=await api('/user/info');select.value=String(user.oid);dashboard.setActor(user);keyMetricSessionReady=true;}catch{/* The API already handles expired sessions. */}
    status(t('failed'),true);select.disabled=false;if(token)void loadSuggestions();
    if(token&&isAdmin&&sourceVisible)void filePanel.load();
  }
};
$('account-close').onclick=()=>$('account-dialog').close();
$('account-form').onsubmit=async event=>{
  event.preventDefault();const submit=$('account-form').querySelector('button[type=submit]');submit.disabled=true;
  $('account-status').textContent='';
  try{
    await api('/user/pwd',{pwd:$('current-password').value,new_pwd:$('new-password').value},'PUT');
    enterprise.hide();enterprise.setAdmin(false);$('account-dialog').close();clearConversation();token='';saveSession('');
    $('workspace').hidden=true;$('login').hidden=false;$('login-tools').hidden=false;$('login-error').textContent=t('passwordChanged');
  }catch{$('account-status').textContent=t('failed');}finally{submit.disabled=false;$('account-form').reset();}
};
$('new-chat').onclick=()=>{if(controller)return;closeMenu();clearConversation();showQA();$('question').value='';status('');history().catch(()=>status(t('failed'),true));void loadSuggestions();$('question').focus();};
$('history-search').oninput=()=>renderHistory();
$('datasource').onchange=()=>{preflight.clear();void loadSuggestions();};
$('semantics-nav').onclick=()=>{void showSemantics();};
$('users-nav').onclick=()=>{userPage=1;void showUsers();};
$('users-workspace').onchange=()=>{$('workspace-edit-name').value=$('users-workspace').selectedOptions[0]?.textContent||'';$('workspace-delete').disabled=$('users-workspace').value==='1';userCreateVariableEditor=null;void loadUsers();};
$('user-create').ontoggle=()=>{if($('user-create').open)renderUserCreateVariables();};
$('workspace-create-form').onsubmit=async event=>{
  event.preventDefault();const submit=event.target.querySelector('button[type=submit]');submit.disabled=true;
  try{
    const created=await api('/system/workspace',{name:$('workspace-create-name').value.trim()},'POST');
    event.target.reset();$('workspace-create').open=false;await showUsers();
    $('users-workspace').value=String(created.id);$('workspace-edit-name').value=created.name;
    $('workspace-delete').disabled=false;await loadUsers();
    $('users-status').textContent=t('workspaceCreated');$('users-status').classList.remove('error');
  }catch{$('users-status').textContent=t('failed');$('users-status').classList.add('error');}
  finally{submit.disabled=false;}
};
$('workspace-edit-form').onsubmit=async event=>{
  event.preventDefault();const submit=event.target.querySelector('button[type=submit]');submit.disabled=true;
  const id=$('users-workspace').value;
  try{
    await api('/system/workspace',{id,name:$('workspace-edit-name').value.trim()},'PUT');
    $('workspace-edit').open=false;await showUsers();$('users-workspace').value=id;await loadUsers();
    $('users-status').textContent=t('workspaceUpdated');$('users-status').classList.remove('error');
  }catch{$('users-status').textContent=t('failed');$('users-status').classList.add('error');}
  finally{submit.disabled=false;}
};
$('workspace-delete').onclick=async()=>{
  const id=$('users-workspace').value;if(!id||id==='1'||!window.confirm(t('workspaceDeleteConfirm')))return;
  $('workspace-delete').disabled=true;
  try{await api('/system/workspace/'+encodeURIComponent(id),undefined,'DELETE');await showUsers();
    $('users-status').textContent=t('workspaceDeleted');$('users-status').classList.remove('error');}
  catch{$('users-status').textContent=t('failed');$('users-status').classList.add('error');$('workspace-delete').disabled=false;}
};
$('user-create-form').onsubmit=async event=>{
  event.preventDefault();const submit=event.target.querySelector('button[type=submit]');submit.disabled=true;
  const workspace=$('users-workspace').value;
  try{
    if(!workspace)throw new Error('workspace');
    await api('/user',{account:$('user-create-account').value.trim(),name:$('user-create-name').value.trim(),
      email:$('user-create-email').value.trim(),oid_list:[workspace],initial_password:$('user-create-password').value,
      ...(userCreateVariableEditor?{system_variables:userCreateVariableEditor.read()}:{})},'POST');
    event.target.reset();$('user-create').open=false;await loadUsers();
    $('users-status').textContent=t('usersCreated');$('users-status').classList.remove('error');
  }catch(error){$('users-status').textContent=error.message===t('usersVariableInvalid')?error.message:t('failed');$('users-status').classList.add('error');}
  finally{submit.disabled=false;$('user-create-password').value='';}
};
async function downloadUserImportFile(path,filename){
  const response=await fetch(apiRoot+path,{headers:{'X-SQLBOT-TOKEN':'Bearer '+token}});
  if(!response.ok||!response.headers.get('Content-Type')?.includes('spreadsheetml.sheet'))throw new Error('download');
  const blob=await response.blob(),url=URL.createObjectURL(blob),link=document.createElement('a');
  link.href=url;link.download=filename;document.body.append(link);link.click();link.remove();
  setTimeout(()=>URL.revokeObjectURL(url),30000);
}
$('users-import-template').onclick=async()=>{
  const button=$('users-import-template');button.disabled=true;
  try{await downloadUserImportFile('/user/template','agentsql-users.xlsx');$('users-status').textContent='';}
  catch{$('users-status').textContent=t('failed');$('users-status').classList.add('error');}
  finally{button.disabled=false;}
};
$('users-import-form').onsubmit=async event=>{
  event.preventDefault();const file=$('users-import-file').files?.[0],button=event.target.querySelector('button[type=submit]');
  if(!file||file.size>4*1024*1024||!(/\.xlsx?$/i).test(file.name)){$('users-status').textContent=t('failed');$('users-status').classList.add('error');return;}
  button.disabled=true;userImportReportKey='';$('users-import-errors').hidden=true;
  try{
    const body=new FormData();body.append('file',file);
    const response=await fetch(apiRoot+'/user/batchImport',{method:'POST',headers:{'X-SQLBOT-TOKEN':'Bearer '+token},body});
    if(response.status===409)throw new Error('password');
    if(!response.ok)throw new Error('upload');
    const envelope=await response.json(),report=envelope.data;
    if(envelope.code!==0||!Number.isInteger(report?.successCount)||!Number.isInteger(report?.errorCount))throw new Error('upload');
    userImportReportKey=typeof report.dataKey==='string'?report.dataKey:'';
    $('users-import-errors').hidden=!userImportReportKey;
    $('users-import-file').value='';await loadUsers();
    $('users-status').textContent=t('usersImportResult').replace('{success}',String(report.successCount)).replace('{error}',String(report.errorCount));
    $('users-status').classList.toggle('error',report.errorCount>0);
  }catch(error){$('users-status').textContent=t(error.message==='password'?'usersImportPassword':'failed');$('users-status').classList.add('error');}
  finally{button.disabled=false;}
};
$('users-import-errors').onclick=async()=>{
  if(!userImportReportKey)return;const button=$('users-import-errors');button.disabled=true;
  try{await downloadUserImportFile('/user/errorRecord/'+encodeURIComponent(userImportReportKey),'agentsql-user-import-errors.xlsx');}
  catch{$('users-status').textContent=t('failed');$('users-status').classList.add('error');}
  finally{button.disabled=false;}
};
$('users-search-form').onsubmit=event=>{event.preventDefault();userPage=1;void loadUsers();};
$('users-prev').onclick=()=>{if(userPage>1){userPage--;void loadUsers();}};
$('users-next').onclick=()=>{if(userPage<userTotalPages){userPage++;void loadUsers();}};
$('variables-nav').onclick=()=>{void showVariables();};
$('permissions-nav').onclick=()=>{void showPermissions();};
$('enterprise-nav').onclick=()=>{if(!$('enterprise-nav').hidden)void showPermissions(true);};
$('models-nav').onclick=()=>{void showModels();};
$('model-reload').onclick=()=>{void loadModel();};
$('model-select').onchange=()=>{modelSelected=$('model-select').value;void loadModel(modelSelected);};
$('model-discover').onclick=()=>{void discoverModels();};
$('model-endpoint').addEventListener('input',clearModelDiscovery);
$('model-key').addEventListener('input',clearModelDiscovery);
$('model-setting-workspace').onchange=()=>{void readWorkspaceModelSettings();};
$('model-setting-choice').onchange=()=>{$('model-setting-save').disabled=$('model-setting-choice').value==='unavailable';};
$('model-setting-save').onclick=async()=>{
  const workspace=$('model-setting-workspace').value,choice=$('model-setting-choice').value,epoch=workspaceModelEpoch;
  if(!modelsVisible||!workspace||!choice||choice==='unavailable')return;
  const button=$('model-setting-save');button.disabled=true;
  try{
    await api('/system/workspace/'+encodeURIComponent(workspace)+'/model',{
      enable_custom_model:choice!=='inherit',custom_model:choice==='inherit'||choice==='disabled'?null:choice},'PUT');
    if(modelsVisible&&epoch===workspaceModelEpoch)workspaceModelStatus(t('modelsWorkspaceSaved'));
  }catch(error){if(modelsVisible&&epoch===workspaceModelEpoch)workspaceModelStatus(t(modelIssue(error,'save')),true);}
  finally{if(modelsVisible&&epoch===workspaceModelEpoch)button.disabled=false;}
};
$('model-supplier').onchange=()=>{modelTemperatureRange();checkModelTokens();};
$('model-add').onclick=()=>{
  if(!modelsVisible||modelWrite||modelRevision===null||!modelCatalog.some(item=>item.default_model)||modelCatalog.length>=101)return;
  modelsEpoch++;modelProbe=null;
  clearModelDiscovery();
  $('workspace-model-settings').hidden=true;workspaceModelEpoch++;
  modelSelected='new';modelRevision=0;modelDirty=false;modelAllowHTTP=false;$('model-form').reset();checkModelTokens();modelTemperatureRange();$('model-key-state').textContent=t('modelsKeyEmpty');
  $('model-mapping').hidden=true;
  const option=node('option',t('modelsNew'));option.value='new';$('model-select').append(option);$('model-select').value='new';
  modelCatalogControls();modelStatus('');
};
$('model-mapping-save').onclick=async()=>{
  if(!modelsVisible||!modelCatalogActive||modelRevision<1)return;
  const id=modelSelected==='default'?modelCatalog.find(item=>item.default_model)?.id:modelSelected;
  if(!id)return;
  const button=$('model-mapping-save');button.disabled=true;
  const epoch=modelsEpoch;let writing=false;
  try{
    const spaces=[...$('model-mapping-options').querySelectorAll('input:checked')].map(input=>input.value);
    const path='/system/aimodel/'+encodeURIComponent(id)+'/ws_mapping';
    const current=await api(path),removed=current.map(String).filter(space=>!spaces.includes(space));
    if(!modelsVisible||epoch!==modelsEpoch)return;
    const resolutions=removed.length?await confirmModelImpact(id,removed):[];
    if(resolutions===null||!modelsVisible||epoch!==modelsEpoch)return;
    writing=true;await api(path,{ws_ids:spaces,resolutions},'PUT');
    if(!modelsVisible||epoch!==modelsEpoch)return;
    const reloaded=await loadModel(modelSelected);
    if(!reloaded||!modelsVisible||modelsEpoch!==epoch+1||$('model-mapping').hidden)return;
    $('model-mapping-status').textContent=t('modelsMappingsSaved');$('model-mapping-status').classList.remove('error');
  }catch(error){if(modelsVisible&&epoch===modelsEpoch){$('model-mapping-status').textContent=t(modelIssue(error,writing?'save':'read'));$('model-mapping-status').classList.add('error');}}
  finally{modelCatalogControls();}
};
$('model-set-default').onclick=async()=>{
  if(modelSelected==='default'||modelSelected==='new'||modelRevision<1)return;
  const button=$('model-set-default'),epoch=modelsEpoch;button.disabled=true;
  try{
    await api('/agentsql/models/'+encodeURIComponent(modelSelected)+'/default',undefined,'PUT');
    if(modelsVisible&&epoch===modelsEpoch&&await loadModel('default')&&epoch+1===modelsEpoch)modelStatus(t('modelsSwitched'));
  }
  catch(error){if(modelsVisible&&epoch===modelsEpoch)modelStatus(t(modelIssue(error,'save')),true);}finally{modelCatalogControls();}
};
$('model-delete').onclick=async()=>{
  if(modelSelected==='default'||modelSelected==='new'||modelRevision<1||!confirm(t('modelsDeleteConfirm')))return;
  const button=$('model-delete');button.disabled=true;
  const id=modelSelected,epoch=modelsEpoch;
  try{
    if(modelCatalogActive){
      const resolutions=await confirmModelImpact(id,null);
      if(resolutions===null||!modelsVisible||epoch!==modelsEpoch)return;
      await api('/system/aimodel/'+encodeURIComponent(id),resolutions,'DELETE');
    }else await api('/agentsql/models/'+encodeURIComponent(id),undefined,'DELETE');
    if(modelsVisible&&epoch===modelsEpoch&&await loadModel('default')&&epoch+1===modelsEpoch)modelStatus(t('modelsDeleted'));
  }
  catch(error){if(modelsVisible&&epoch===modelsEpoch)modelStatus(t(modelIssue(error,'save')),true);}finally{modelCatalogControls();}
};
$('model-check').onclick=async()=>{
  if(!modelsVisible||modelWrite||modelProbe||modelRevision===null||modelRevision===0)return;
  if(!checkModelTokens())return;
  if(modelDirty){modelStatus(t('modelsDirty'),true);return;}
  const epoch=modelsEpoch,probe=modelProbe={};modelCatalogControls();modelStatus(t('modelsChecking'));
  const path=modelSelected==='default'?'/agentsql/model/check':'/agentsql/models/'+encodeURIComponent(modelSelected)+'/check';
  try{
    const result=await api(path,undefined,'POST');
    if(epoch===modelsEpoch&&modelProbe===probe){
      const ok=result?.reachable===true;
      modelStatus(t(modelDirty?'modelsDirty':ok?'modelsCheckSuccess':'modelsProbeFailed'),modelDirty||!ok);
    }
  }catch(error){
    if(epoch===modelsEpoch&&modelProbe===probe)modelStatus(t(modelIssue(error,'check')),true);
  }finally{if(modelProbe===probe){modelProbe=null;modelCatalogControls();}}
};
$('model-form').onsubmit=async event=>{
  event.preventDefault();if(!modelsVisible||modelWrite||modelRevision===null)return;
  if(!checkModelTokens()){$('model-max-tokens').focus();return;}
  if(!modelAddressValid($('model-endpoint').value,modelAllowHTTP)){
    modelStatus(t('modelsAddressInvalid'),true);$('model-endpoint').focus();return;
  }
  const epoch=modelsEpoch,submit=event.target.querySelector('button[type=submit]');
  if(submit.disabled)return;
  submit.disabled=true;
  const temperature=$('model-temperature').value,thinking=$('model-thinking').value;
  const update={revision:modelRevision,supplier:Number($('model-supplier').value),name:$('model-name').value.trim(),base_model:$('model-base').value.trim(),
    api_domain:$('model-endpoint').value.trim(),max_tokens:Number($('model-max-tokens').value),temperature:temperature===''?null:Number(temperature),
    enable_thinking:$('model-thinking').hidden||thinking==='default'?null:thinking==='enabled'};
  if($('model-key').value!=='')update.api_key=$('model-key').value;
  const before=new Set(modelCatalog.map(item=>String(item.id)));
  const path=modelSelected==='new'?'/agentsql/models':modelSelected==='default'?'/agentsql/model':'/agentsql/models/'+encodeURIComponent(modelSelected);
  const method=modelRevision===0?'POST':'PUT';
  clearModelDiscovery();modelProbe=null;
  const request=modelWrite={};modelCatalogControls();modelStatus(t('modelsSaving'));
  let saved=false;
  try{
    saved=await api(path,update,method)===true;
    if(epoch!==modelsEpoch)return;
    if(!saved)throw new Error();
    $('model-key').value='';
    let selected=modelSelected;
    if(modelSelected==='new'){
      const catalog=await api('/agentsql/models');
      if(epoch!==modelsEpoch)return;
      const created=catalog.filter(item=>!before.has(String(item.id)));
      if(created.length!==1)throw new Error();
      selected=String(created[0].id);
    }
    const readBack=await loadModel(selected);
    if(modelsVisible&&modelsEpoch===epoch+1&&modelWrite===request){
      if(readBack&&modelRevision>0&&modelSelected===selected)modelStatus(t('modelsSaved'));
      else if(modelRevision===null||modelRevision===0||modelSelected!==selected){
        modelRevision=null;modelStatus(t('modelsSavedReadFailed'),true);
      }
    }
  }catch(error){
    if(epoch===modelsEpoch&&modelWrite===request){
      $('model-key').value='';
      const issue=saved?'modelsSavedReadFailed':modelIssue(error,'save');
      if(saved||['modelsSaveUnknown','modelsConflict','modelsGone','modelsForbidden'].includes(issue))modelRevision=null;
      modelStatus([t(issue),!saved&&update.api_key?t('modelsKeyRetry'):''].filter(Boolean).join(' '),true);
    }
  }finally{if(modelWrite===request){modelWrite=null;modelCatalogControls();}}
};
$('variable-search-form').onsubmit=event=>{event.preventDefault();variablePage=1;void loadVariables();};
$('variable-prev').onclick=()=>{if(variablePage>1){variablePage--;void loadVariables();}};
$('variable-next').onclick=()=>{if(variablePage<variableTotalPages){variablePage++;void loadVariables();}};
$('variable-cancel').onclick=resetVariableForm;
$('variable-type').onchange=()=>{$('variable-values').value='';$('variable-range-min').value='';$('variable-range-max').value='';$('variable-kv-rows').replaceChildren();toggleVariableValueEditor();};
$('variable-kv-add').onclick=()=>{if($('variable-kv-rows').children.length<100)addVariableKVRow();};
$('variable-form').onsubmit=async event=>{
  event.preventDefault();const button=event.target.querySelector('button[type=submit]');button.disabled=true;
  const lines=$('variable-values').value.split(/\r?\n/).map(value=>value.trim()).filter(Boolean);
  let values=lines;
  const kind=$('variable-type').value;
  if(kind==='kv'){
    values=[...$('variable-kv-rows').children].map(row=>({key:row.querySelector('[data-kv-key]').value.trim(),value:row.querySelector('[data-kv-value]').value.trim()}));
    if(!values.length||values.length>100||values.some(pair=>!pair.key||!pair.value)||new Set(values.map(pair=>pair.key)).size!==values.length){variableStatus(t('failed'),true);button.disabled=false;return;}
  }else if(kind==='number'||kind==='datetime'){
    const from=$('variable-range-min').value,to=$('variable-range-max').value;
    if(!from||!to){variableStatus(t('failed'),true);button.disabled=false;return;}
    values=kind==='number'?[Number(from),Number(to)]:[from,to];
    if(kind==='number'&&(!values.every(Number.isFinite)||values[0]>values[1])||kind==='datetime'&&from>to){variableStatus(t('failed'),true);button.disabled=false;return;}
  }else{
    if(!lines.length||lines.length>100){variableStatus(t('failed'),true);button.disabled=false;return;}
  }
  const input={name:$('variable-name').value.trim(),var_type:$('variable-type').value,value:values};
  if(variableEditingID!==null)input.id=variableEditingID;
  try{await api('/sys_variable/save',input);resetVariableForm();await loadVariables();variableStatus(t('variablesSaved'));}
  catch{variableStatus(t('failed'),true);}finally{button.disabled=false;}
};
$('sources-nav').onclick=()=>{void showSources();};
$('file-start').onclick=()=>{
  if(!token||!isAdmin||controller)return;
  void showSources();
  $('source-import').open=true;
  $('source-import').querySelector('summary').focus();
  $('source-import').scrollIntoView({block:'start'});
};
new MutationObserver(()=>{
  if($('sources').hidden||$('workspace').hidden)filePanel.clear();
}).observe($('sources'),{attributes:true,attributeFilter:['hidden']});
$('dashboards-nav').onclick=()=>{void showDashboards();};
$('source-search-form').onsubmit=event=>{event.preventDefault();renderSourceList();};
$('source-delete').onclick=()=>{void deleteSelectedSource();};
$('source-select').onclick=()=>{void openTableChoices();};
$('source-select-form').onsubmit=event=>{void saveTableChoices(event);};
$('import-file').onchange=()=>{clearImportStage();filePanel.message(t('importFileChanged'));};
$('import-preview').onclick=()=>{void previewImport();};
$('source-import-form').onsubmit=event=>{void saveImport(event);};
$('semantic-terms').onclick=()=>{semanticKind='terms';semanticPage=1;$('semantic-search').value='';semanticStatus('');hideSemanticForm();void loadSemantics();};
$('semantic-examples').onclick=()=>{semanticKind='examples';semanticPage=1;$('semantic-search').value='';semanticStatus('');hideSemanticForm();void loadSemantics();};
$('semantic-metrics').onclick=()=>{semanticKind='metrics';semanticPage=1;$('semantic-search').value='';semanticStatus('');hideSemanticForm();void loadSemantics();};
$('semantic-recommendations').onclick=()=>{semanticKind='recommendations';semanticStatus('');hideSemanticForm();void loadSemantics();};
$('recommendation-source').onchange=()=>{void loadRecommendationSettings();};
$('recommendation-form').onsubmit=event=>{void saveRecommendationSettings(event);};
$('semantic-add').onclick=()=>openSemanticForm();
$('semantic-cancel').onclick=()=>hideSemanticForm();
$('semantic-form').onsubmit=event=>{void saveSemantic(event);};
$('semantic-search-form').onsubmit=event=>{event.preventDefault();semanticPage=1;void loadSemantics();};
$('semantic-prev').onclick=()=>{if(semanticPage>1){semanticPage--;void loadSemantics();}};
$('semantic-next').onclick=()=>{if(semanticPage<semanticTotalPages){semanticPage++;void loadSemantics();}};
$('language').onclick=async()=>{const next=lang==='en'?'zh-CN':'en';if(token){try{await api('/user/language',{language:next},'PUT');}catch{status(t('failed'),true);return;}}lang=next;preference('agentsql-chatbi-language',lang);translate();knowledge.translate();void keyMetrics.load();if($('key-dialog').open)void loadAPIKeys();if(token&&!sourceList.length)status(t('empty'),true);renderHistory();assistants.language();chatSettings.language();supportDesk.translate();if(chatSettings.visible())return;if(dashboard.visible()){dashboard.language();}else if(usersVisible){userCreateVariableEditor?.refresh();void loadUsers();}else if(variablesVisible){$('variable-editor').querySelector('summary').textContent=t(variableEditingID===null?'variablesAdd':'variablesEdit');void loadVariables();}else if(modelsVisible){void loadModel();}else if(enterprise.visible()){enterprise.language();}else if(permissions.visible()){permissions.language();}else if(semanticVisible){semanticStatus('');hideSemanticForm();void loadSemantics();}else if(sourceVisible){void showSources();}else if(current&&!assistants.visible())open(current);};
$('theme').onclick=()=>theme(document.documentElement.dataset.theme==='dark'?'light':'dark');
$('login-theme').onclick=$('theme').onclick;
$('login-language').onclick=$('language').onclick;
$('cancel').onclick=()=>controller?.abort();
$('question-form').onsubmit=event=>{
  event.preventDefault();
  return metricIntent.submit(sendQuestion);
};
async function sendQuestion({source,question,draft,metric},sameInput){
  if(controller||!token||!sameInput())return;
  const library=knowledge.pick();
  if(library===null){status(t('knowledgeNotReady'),true);return;}
  if(library&&metric){status(t('knowledgeAndMetric'),true);return;}
  keyMetrics.clear();
  knowledge.freeze(true,!!current);
  // Sending a question replaces any still-loading history view and fences
  // its late response, just like opening another conversation does.
  const epoch=++conversationEpoch,requestToken=token;
  $('datasource').disabled=true;$('question-metric').disabled=true;
  conversationTarget=null;controller=new AbortController();const signal=controller.signal;
  const active=()=>epoch===conversationEpoch&&token===requestToken&&!signal.aborted;
  preflight.clear();
  let streaming=false,completed=false,reference='';
  $('send').disabled=true;$('cancel').hidden=false;status(t('working'));
  try{
    if(!current){
      const chat=await api('/chat/start',{datasource:source,question,origin:0,...(library?{knowledge_id:library}:{})},'POST',signal);
      if(!active())return;
      // Never dispatch a question for a draft or metric replaced during chat creation.
      if(!sameInput()||knowledge.pick()!==library){status(t('metricIntentChanged'),true);return;}
      if((chat.knowledge_id||'')!==library)throw new Error('library');
      current=String(chat.id);$('datasource').disabled=true;
    }
    const chatID=current;$('welcome').hidden=true;
    if(metric){
      await api('/agentsql/metrics/'+encodeURIComponent(metric.id)+'/ask',{chat_id:chatID,question,version:metric.version,...(metric.window?{window:metric.window}:{})},'POST',signal);
    }else{
    const response=await fetch(apiRoot+'/chat/question',{method:'POST',headers:{'Content-Type':'application/json','X-SQLBOT-TOKEN':'Bearer '+requestToken},body:JSON.stringify({chat_id:chatID,question}),signal});
    reference=response.headers?.get('X-AgentSQL-Reference');
    if(!response.ok)throw Object.assign(new Error('request'),{status:response.status,askCode:response.headers?.get('X-AgentSQL-Question-Issue')});
    streaming=true;
    if(!response.body)throw new Error('incomplete');
    const reader=response.body.getReader(),decoder=new TextDecoder();let pending='',finished=false,streamID=null;
    while(true){
      const {value,done}=await reader.read();if(done)break;
      pending=(pending+decoder.decode(value,{stream:true})).replace(/\r\n/g,'\n');let boundary;
      while((boundary=pending.indexOf('\n\n'))>=0){
        const block=pending.slice(0,boundary);pending=pending.slice(boundary+2);
        for(const line of block.split('\n')){
          if(!line.startsWith('data:'))continue;
          const item=JSON.parse(line.slice(5));
          if(item.type==='id'&&recordID(item.id))streamID=item.id;
          if(item.type==='error'){
            streaming=false;
            throw Object.assign(new Error('request'),{askCode:item.code,failedID:streamID});
          }
          if(item.type==='finish')finished=true;
        }
      }
    }
    if(!finished)throw new Error('incomplete');
    }
    if(!active())return;
    completed=true;streaming=false;
    const chat=await api('/chat/'+encodeURIComponent(chatID)+'/with_data',undefined,'GET',signal);
    if(!active())return;
    if((chat.knowledge_id||'')!==library)throw new Error('library');
    show(chat);
    if($('question').value===draft)$('question').value='';
    try{await history();}catch(error){
      if(!active())return;
      if(error.status===401||error.status===403)throw error;
      status(t('historyFailed'),true);return;
    }
    if(active())status('');
  }catch(error){
    if(epoch===conversationEpoch&&requestToken===token){
      const cancelled=error.name==='AbortError'||signal.aborted;

      const message=cancelled?'cancelled':askFailureText(streaming?'incomplete':error.askCode,error.status);
      if(message==='sessionExpired'){loginFailure('sessionExpired');return;}
      if(!cancelled){
        if(error.failedID){
          refreshAccess();void knowledge.load(library);
          if(qaDisplay.log)showFailedExecution(error.failedID);
        }else if(error.message==='library'||(library&&[403,404,409].includes(error.status))){
          refreshAccess();status(knowledge.reject(),true);return;
        }else{clearConversation();void knowledge.load();}
      }
      const reason=error.failedID&&qaDisplay.log?t(message)+' '+t('traceFailed'):t(message);
      const reload=completed&&!cancelled&&(!error.status||error.status>=500);
      status(reload?t('askReload'):reason,!cancelled);
      if(!cancelled)preflight.failure(error,reload?'askReload':message,reference);
    }
  }finally{
    controller=null;knowledge.freeze(false,!!current);$('send').disabled=false;$('cancel').hidden=true;
    $('datasource').disabled=Boolean(current);$('question-metric').disabled=false;
  }
}
if(token)void startWorkspace(true);
