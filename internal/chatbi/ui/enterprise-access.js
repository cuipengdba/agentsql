// Workspace-local draft. The server is authoritative for bindings, row scope,
// schema validation and the short-lived preview used for the atomic commit.
const fields = {
  departments: ['id', 'name', 'parent_id'],
  roles: ['id', 'name'],
  members: ['user_id', 'department_id', 'person_key', 'role_ids'],
  resources: ['id', 'datasource_id', 'schema', 'table', 'owner_column', 'department_column']
};
const limits = { departments:100, roles:100, members:100, resources:128, grants:256 };
const key = value => typeof value === 'string' && /^[A-Za-z0-9_.-]{1,64}$/.test(value);
// /user/pager returns numbers only for browser-safe IDs. Keep all keys
// canonical strings and refuse unsafe numbers, even if supplied by a proxy.
export function memberLookupID(value) {
  const str = Number.isSafeInteger(value) ? String(value) : value;
  return id(str) ? str : '';
}
const id = value => typeof value === 'string' && /^[1-9][0-9]{0,18}$/.test(value) && BigInt(value) <= 9223372036854775807n;
const identifier = value => typeof value === 'string' && /^[A-Za-z_][A-Za-z0-9_]{0,62}$/.test(value);
const unique = values => new Set(values).size === values.length;
const rowID = row => row.user_id ?? row.id;
const matchID = (rows, value) => rows.find(row => rowID(row) === value);
const types = ['user','role','department','subtree'];
const scopes = ['self','department','subtree'];
const route = '/enterprise/access';

export function parseDirectory(kind, text) {
  const schema = fields[kind];
  if (!Array.isArray(schema) || typeof text !== 'string' || text.length > 131072) throw new Error('format');
  const lines = text.replace(/^\uFEFF/, '').split(/\r?\n/).filter(line => line.trim());
  if (!lines.length || lines.length > limits[kind] + 1) throw new Error('limit');
  const sep = lines[0].includes('\t') ? '\t' : ',';
  if (lines[0] === schema.join(sep)) lines.shift();
  if (!lines.length) throw new Error('format');
  // Paste a plain table from a spreadsheet. Do not guess about quotes or formulas.
  return lines.map(line => {
    const parts = line.split(sep).map(v => v.trim());
    if (parts.length !== schema.length || parts.some(s => /["\r\n]/.test(s) || /^[=+@]/.test(s))) throw new Error('format');
    const row = Object.fromEntries(schema.map((field,i) => [field,parts[i]]));
    if (kind === 'members') row.role_ids = row.role_ids ? row.role_ids.split('|').map(v => v.trim()) : [];
    return row;
  });
}

// Validate references before replacing the draft. No implicit cascading deletion.
export function policyIssue(policy) {
  if (!policy || Object.keys(limits).some(k => !Array.isArray(policy[k]) || policy[k].length > limits[k])) return 'limit';
  const {departments,roles,members,resources,grants,templates=[]} = policy;
  if (!Array.isArray(templates) || templates.length > 128) return 'templateLimit';
  if (!unique(templates.map(row=>row.id))) return 'duplicate';
  if (Object.keys(fields).some(k => !unique(policy[k].map(rowID)))) return 'duplicate';
  for (const row of [...departments,...roles,...templates]) {
    if (!key(row.id) || typeof row.name !== 'string' || !row.name || row.name.trim() !== row.name ||
        /[\u0000-\u001f]/.test(row.name) || new TextEncoder().encode(row.name).length > 128) return 'key';
  }
  const parents = new Map(departments.map(d => [d.id,d.parent_id]));
  for (const department of departments) {
    let current = department.id;
    for (let depth=0; current !== ''; depth++) {
      if (depth >= 16 || !parents.has(current)) return 'tree';
      current = parents.get(current);
    }
  }
  if (!unique(members.map(m => m.person_key))) return 'duplicate';
  for (const member of members) {
    if (!id(member.user_id) || !parents.has(member.department_id) || !key(member.person_key) ||
        !Array.isArray(member.role_ids) || !unique(member.role_ids) ||
        member.role_ids.some(r => !matchID(roles,r))) return 'member';
  }
  if (!unique(resources.map(r => [r.datasource_id,r.schema,r.table].join('.')))) return 'duplicate';
  for (const r of resources) {
    if (!key(r.id) || !id(r.datasource_id) || !identifier(r.schema) || !identifier(r.table) ||
        r.owner_column === r.department_column || [r.owner_column,r.department_column].some(c => c !== '' && !identifier(c))) return 'table';
  }
  for (const g of grants) {
    const group = g.subject_type === 'user' ? members : g.subject_type === 'role' ? roles : departments;
    if (!types.includes(g.subject_type) || !matchID(group,g.subject_id)) return 'reference';
    if (g.template_id !== undefined && (!key(g.template_id) || !matchID(templates,g.template_id) ||
        g.scope !== undefined || g.resource_ids !== undefined)) return 'templateReference';
  }
  for (const g of [...templates,...grants.filter(item=>item.template_id===undefined)]) {
    if (!scopes.includes(g.scope) || !Array.isArray(g.resource_ids) || !g.resource_ids.length || !unique(g.resource_ids)) return 'reference';
    for (const name of g.resource_ids) {
      const r = matchID(resources,name);
      if (!r) return 'reference';
      if (!(g.scope === 'self' ? r.owner_column : r.department_column)) return 'column';
    }
  }
  return '';
}

function resolvedGrant(policy, grant) {
  if (!grant.template_id) return grant;
  const template = matchID(policy.templates,grant.template_id);
  return {...grant,scope:template.scope,resource_ids:template.resource_ids};
}
function isState(state) {
  return Number.isSafeInteger(state?.revision) && state.revision >= 0 && !policyIssue(state.policy);
}
// Explain conflicts before sending the draft. This never creates a decision or
// a grant. The server must still return a matching preview before confirmation.
export function reviewDraft(state) {
  const issue = policyIssue(state.policy);
  if (issue) return {issue};
  const size = new TextEncoder().encode(JSON.stringify({...state,digest:'0'.repeat(75),confirm_workspace_lock:true})).length;
  if (size > 65536) return {issue:'size'};
  const {departments,members,resources,grants} = state.policy;
  const descendants = new Map(departments.map(d=>[d.id,new Set()]));
  for (const item of departments) {
    for (let parent=item.id; parent; parent=matchID(departments,parent).parent_id) descendants.get(parent).add(item.id);
  }
  const byTable = new Map(resources.map(r=>[r.id,r.datasource_id]));
  const bindings = new Set(),expected = new Map();
  for (const grant of grants) {
    const g = resolvedGrant(state.policy,grant);
    const targets = members.filter(m => {
      if (g.subject_type === 'user') return g.subject_id === m.user_id;
      if (g.subject_type === 'role') return m.role_ids.includes(g.subject_id);
      if (g.subject_type === 'department') return m.department_id === g.subject_id;
      return descendants.get(g.subject_id).has(m.department_id);
    });
    if (!targets.length) return {issue:'unmatched'};
    for (const member of targets) {
      const count = g.scope === 'subtree' ? descendants.get(member.department_id).size : 1;
      for (const resource of g.resource_ids) {
        const pair = member.user_id+'/'+resource;
        if (expected.has(pair) && expected.get(pair).scope !== g.scope) return {issue:'conflict',pair};
        expected.set(pair,{scope:g.scope,count});
        bindings.add(member.user_id+'/'+byTable.get(resource));
        if (bindings.size > 100 || expected.size > 1024) return {issue:'expanded'};
      }
    }
  }
  return {expected};
}

function isPreview(data, request, expected) {
  if (data?.revision !== request.revision || typeof data.digest !== 'string' || !data.digest || data.digest.length > 256 ||
      !Number.isSafeInteger(data.removed) || data.removed < 0 || !Array.isArray(data.decisions) ||
      data.decisions.length !== expected.size) return false;
  const seen = new Set();
  for (const d of data.decisions) {
    const pair = d.user_id + '/' + d.resource_id;
    if (!id(d.user_id) || !key(d.resource_id) || !expected.has(pair) || seen.has(pair) ||
        expected.get(pair).scope !== d.scope || expected.get(pair).count !== d.value_count) return false;
    seen.add(pair);
  }
  return impactMatches(data,expected);
}

// A missing or contradictory impact report cannot be confirmed. Removed pairs
// need not appear in the new directory. A transfer may keep the same key count.
export function impactMatches(data,expected) {
  if (!Array.isArray(data.changes) || data.changes.length > 2048) return false;
  const users = new Set(), seen = new Set();
  for (const item of data.changes) {
    const pair = item.user_id+'/'+item.resource_id;
    const after = expected.get(pair);
    if (!id(item.user_id) || !key(item.resource_id) || seen.has(pair) ||
        !['added','changed','removed'].includes(item.change)) return false;
    if (item.change === 'added') {
      if (item.before_scope !== '' || item.before_count !== 0) return false;
    } else if (!scopes.includes(item.before_scope) || !Number.isInteger(item.before_count) || item.before_count < 1 || item.before_count > 100) return false;
    if (item.change === 'removed') {
      if (after || item.after_scope !== '' || item.after_count !== 0) return false;
    } else if (!after || after.scope !== item.after_scope || after.count !== item.after_count) return false;
    users.add(item.user_id);
    seen.add(pair);
  }
  return users.size === data.affected_users;
}

export function setupEnterpriseAccess({api,node,get,canOpen,session,sources,language}) {
  const $ = get;
  const root = $('enterprise-access');
  const nav = $('enterprise-nav');
  const tr = (zh,en) => language() === 'en' ? en : zh;
  let context = null;

  function hide() {
    const old = context;
    context = null;
    old?.controller.abort();
    nav.classList.remove('active');
    root.hidden = true;
    root.replaceChildren();
  }
  function valid(c) {
    return c === context && canOpen() && c.workspace === $('account-workspace').value && c.session === session();
  }
  function setAdmin(allowed) {
    nav.hidden = !allowed;
    if (!allowed) hide();
  }
  function button(text, fn, cls='') {
    const el = node('button',text,cls);
    el.type = 'button';
    el.onclick = fn;
    return el;
  }
  function block(name,...children) {
    const el = node('div',undefined,'ea-'+name);
    el.append(...children);
    return el;
  }
  function label(text,control) {
    const el = node('label');
    el.append(node('span',text),control);
    return el;
  }
  function option(value,text) {
    const el = node('option',text);
    el.value = value;
    return el;
  }
  function select(pairs,selected='') {
    const el = node('select');
    el.append(...pairs.map(([value,text])=>option(value,text)));
    el.value = selected;
    return el;
  }
  function check(title,checked,onchange) {
    const el = node('input');
    el.type = 'checkbox';
    el.checked = checked;
    el.onchange = () => onchange(el.checked);
    const wrap = node('label',undefined,'ea-check');
    wrap.append(el,node('span',title));
    return wrap;
  }
  function table(headers, rows, empty) {
    if (!rows.length) return block('empty',node('p',empty));
    const el = node('table'), head = node('thead'), body = node('tbody'), title = node('tr');
    title.append(...headers.map(text => node('th',text)));
    head.append(title);
    for (const cells of rows) {
      const row = node('tr');
      for (const cell of cells) {
        const td = node('td');
        td.append(typeof cell === 'object' ? cell : node('span',String(cell)));
        row.append(td);
      }
      body.append(row);
    }
    el.append(head,body);
    return block('table',el);
  }
  const kinds = () => ({
    departments:tr('部门','Departments'),roles:tr('业务角色','Business roles'),members:tr('员工','Staff'),
    resources:tr('隔离表','Tables'),templates:tr('授权模板','Templates'),grants:tr('批量授权','Grants'),preview:tr('预览与提交','Review')
  });
  const typeName = type => ({
    user:tr('用户','User'),role:tr('角色','Role'),department:tr('指定部门员工','Department members'),
    subtree:tr('指定部门及下属员工','Department and descendants')
  })[type];
  const scopeName = scope => ({
    self:tr('仅本人','Own records'),department:tr('所在部门','Own department'),
    subtree:tr('所在部门及下属部门','Own department and descendants')
  })[scope];
  const columnNames = () => ({
    id:tr('标识','ID'),name:tr('名称','Name'),parent_id:tr('上级部门','Parent department'),
    user_id:tr('用户 ID','User ID'),person_key:tr('员工业务键','Employee key'),department_id:tr('所属部门','Department'),
    role_ids:tr('业务角色','Business roles'),datasource_id:tr('数据源 ID','Datasource ID'),
    schema:tr('模式','Schema'),table:tr('表名','Table'),owner_column:tr('员工键列','Employee column'),
    department_column:tr('部门键列','Department column')
  });
  const messages = () => ({
    loading:tr('正在读取当前工作空间的策略…','Loading this workspace policy…'),
    templateLimit:tr('最多可创建 128 份授权模板。','Create up to 128 templates.'),
    templateReference:tr('请先解除引用此模板的授权。模板授权不能同时指定其他范围或表。','Remove references first. Template grants cannot include separate tables or scopes.'),
    templateTables:tr('请为模板至少选择一张表。','Select at least one table for the template.'),
    size:tr('策略连同确认信息超过 64 KiB，请精简记录或合并重复授权。','Policy and confirmation exceed 64 KiB. Reduce entries or consolidate grants.'),
    unmatched:tr('所选角色或部门中没有可匹配的员工，请检查员工归属。','A selected role or department has no matching members. Check assignments.'),
    expanded:tr('预览最多支持 100 组员工与数据源关联、1024 个有效授权。','Review supports up to 100 user–datasource pairs and 1,024 effective decisions.'),
    conflict:tr('同一人同一表的行范围冲突。请检查用户 ID 与隔离表标识','Conflicting scopes for one user and table. Check user ID and table ID'),
    working:tr('正在校验成员、数据源绑定和表结构…','Checking members, datasource bindings and table structure…'),
    saving:tr('正在提交，请等待结果。','Applying policy. Wait for confirmation.'),
    saved:tr('策略已提交。已按新版本重新载入。','Policy applied. The new revision is loaded.'),
    staged:tr('草稿已更新。预览并提交后才会生效。','Draft updated. Review and apply it to make changes effective.'),
    stale:tr('策略、绑定或预览已变化。请重新读取，核对差异后再提交。','Policy, bindings or preview changed. Reload and review changes before applying.'),
    blocked:tr('请检查工作空间管理权限、个人数据源绑定和网关可用性。','Check workspace administration rights, personal datasource bindings and gateway availability.'),
    invalid:tr('校验未通过。请检查角色或部门是否有匹配员工、同一员工同一表是否有冲突范围，以及列类型。','Validation failed. Check subject membership, conflicting scopes for the same user and table, and column types.'),
    failure:tr('读取或预览失败，请核对连接并重试。','Load or preview failed. Check the connection and retry.'),
    uncertain:tr('提交结果未确认。请重新读取策略，确认当前版本后再操作。','Apply result unknown. Reload the policy to confirm its revision before continuing.'),
    malformed:tr('策略或预览数据不完整，已停止操作。请重新读取。','Incomplete policy or preview. Actions stopped. Reload to continue.'),
    confirm:tr('请先确认默认拒绝和受影响范围。','Confirm the default denial and affected scope first.'),
    empty:tr('请选择至少一个授权对象和一张表。','Select at least one recipient and one table.'),
    member:tr('用户 ID 须为正整数。请核对员工键、部门和分配的角色。','Use a positive user ID. Check employee key, department and assigned roles.'),
    tree:tr('上级部门不存在、层级循环或深度超过 16 层。','Parent missing, hierarchy cycle or more than 16 levels.'),
    duplicate:tr('标识、员工键或同一数据源下的表重复。导入仅新增，修改已有项请点编辑。','Duplicate ID, employee key or table. Imports only add records. Use Edit for existing records.'),
    column:tr('所选表缺少该范围需要的隔离列。','A selected table lacks the isolation column for this scope.'),
    table:tr('请检查数据源 ID、模式、表名和隔离列。两列至少填一列，且不得重名。','Check datasource ID, schema, table and isolation columns. Supply at least one column. Names must differ.'),
    key:tr('标识须为 1–64 位英文、数字、点、下划线或短横线。名称最长 128 字节。','Use 1–64 letters, numbers, dots, underscores or hyphens for IDs. Names allow up to 128 bytes.'),
    reference:tr('请先处理引用此项的模板、授权、员工或子部门。','Resolve references in templates, grants, staff or subdepartments first.'),
    format:tr('请按列顺序粘贴。用制表符或英文逗号分隔，保留空列，不含引号或公式。','Paste tab- or comma-separated rows in column order. Keep empty fields. No quotes or formulas.'),
    limit:tr('检查内容和上限。最多 100 部门、100 角色、100 员工、128 表、256 组授权。','Check input. Limits are 100 departments, 100 roles, 100 staff, 128 tables and 256 grants.')
  });


  function notify(c, key='', error=false) {
    if (!valid(c)) return;
    c.message = key;
    c.error = error;
    c.notice.className = error ? 'ea-error' : 'ea-note';
    c.notice.textContent = messages()[key] || '';
    if (error) c.notice.focus();
  }
  function failure(c,e,applying=false) {
    if (!valid(c)) return;
    const issue = ({403:'blocked',409:'stale',422:'invalid',400:'invalid'})[e.status] || (applying ? 'uncertain' : 'failure');
    c.preview = null;
    if (c.kind === 'preview') c.kind='grants';
    c.locked = ['uncertain','blocked','stale','malformed'].includes(issue);
    c.busy = false;
    draw(c,issue,true);
  }
  async function show() {
    if (!canOpen() || !session() || !$('account-workspace').value) return;
    hide();
    const c = context = {workspace:$('account-workspace').value,session:session(),controller:new AbortController(),
      busy:true,kind:'departments',names:new Map(),dirty:false,locked:false,preview:null};
    const workspace = $('account-workspace');
    c.label = workspace.selectedOptions?.[0]?.textContent || c.workspace;
    root.hidden = false;
    nav.classList.add('active');
    draw(c,'loading');
    try {
      const state = await api(route,undefined,'GET',c.controller.signal);
      if (!valid(c)) return;
      if (!isState(state)) throw new Error('state');
      c.state = {revision:state.revision,policy:state.policy};
      c.kind = state.revision > 0 ? 'grants' : 'departments';
      c.busy = false;
      draw(c);
    } catch(e) { failure(c,e); }
  }
  function navigate(c,kind) {
    if (!valid(c) || c.busy || c.locked) return;
    c.kind = kind;
    c.editor = null;
    c.preview = null;
    draw(c);
  }
  function update(c,kind,rows) {
    if (!valid(c) || c.busy || c.locked) return;
    const policy = {...c.state.policy,[kind]:rows};
    const issue = policyIssue(policy);
    if (issue) return notify(c,issue,true);
    c.state = {revision:c.state.revision,policy};
    c.dirty = true;
    c.preview = c.editor = null;
    draw(c,'staged');
  }
  const nameOf = row => row.name + ' · ' + row.id;
  const staffName = (c,m) => (c.names.get(m.user_id) || m.person_key) + ' · #' + m.user_id;
  const tableName = r => r.schema + '.' + r.table + ' · #' + r.datasource_id;
  const recipients = (c,type) => {
    const p = c.state.policy;
    if (type === 'user') return p.members.map(m => [m.user_id,staffName(c,m)]);
    return (type === 'role' ? p.roles : p.departments).map(d => [d.id,nameOf(d)]);
  };
  function departmentTree(rows) {
    const list = node('ul');
    function visit(parent,ul) {
      for (const row of rows.filter(d => d.parent_id === parent)) {
        const li = node('li'), children = node('ul');
        li.append(node('strong',row.name),node('small',row.id));
        visit(row.id,children);
        if (children.children.length) li.append(children);
        ul.append(li);
      }
    }
    visit('',list);
    return list;
  }
  function directory(c) {
    const kind = c.kind, p = c.state.policy, rows = p[kind];
    const help = {
      departments:tr('部门标识须与数据库部门键一致。先建上级部门，根部门留空。','Use department keys from the database. Start with parent departments. Leave the root parent blank.'),
      roles:tr('业务角色用于批量选人，不授予系统管理权限。','Business roles group staff for selection. They give no administrative rights.'),
      members:tr('仅映射本空间已有用户。员工业务键必须唯一，角色可多选。','Map existing workspace users. Each employee key must be unique. Multiple roles are allowed.'),
      resources:tr('仅限 PostgreSQL 单表。员工键列与部门键列使用 text 或 varchar，按需填写至少一列。每位员工须已绑定同一受控数据源。','PostgreSQL single tables only. Provide at least one employee or department column of type text or varchar. Each recipient needs a binding to the same controlled datasource.')
    };
    const edit = i => {
      if (!valid(c) || c.busy || c.locked) return;
      c.editor = {index:i,kind};
      draw(c);
    };
    const header = block('bar',node('h2',kinds()[kind]+' · '+rows.length+' / '+limits[kind]),
      block('actions',button(tr('粘贴导入','Paste rows'),()=>edit(-2)),button(tr('新增','Add'),()=>edit(-1),'primary')));
    const view = block('panel',header,node('p',help[kind]));
    if (c.editor) {
      header.hidden = true;
      view.append(editor(c));
      return view;
    }
    const columns = columnNames();
    const values = rows.map((r,i) => {
      const cells = fields[kind].map(f => {
        if (f === 'user_id') return staffName(c,r);
        if (f === 'role_ids') return r[f].map(k => matchID(p.roles,k).name).join(', ') || '—';
        if (f === 'parent_id' || f === 'department_id') return r[f] ? nameOf(matchID(p.departments,r[f])) : '—';
        return r[f] || '—';
      });
      const remove = () => {
        if (valid(c) && window.confirm(tr('从草稿移除此项？','Remove this item from the draft?'))) update(c,kind,rows.filter((_,n) => n!==i));
      };
      return [...cells,block('actions',button(tr('编辑','Edit'),()=>edit(i)),button(tr('移除','Remove'),remove,'ea-danger'))];
    });
    const grid = table([...fields[kind].map(f=>columns[f]),tr('操作','Actions')],values,tr('暂无记录，可新增或从表格粘贴。','No records. Add one or paste from a spreadsheet.'));
    if (kind === 'departments' && rows.length) view.append(block('split',block('tree',departmentTree(rows)),grid));
    else view.append(grid);
    return view;
  }
  function editor(c) {
    const {kind,index} = c.editor, p=c.state.policy, rows=p[kind], row=rows[index] || {};
    const form=node('form',undefined,'ea-form'), inputs={}, names=columnNames();
    const controls=block('fields');
    if (index === -2) {
      const area = node('textarea');
      area.rows = 7;
      area.required = true;
      area.maxLength = 131072;
      area.placeholder = fields[kind].join('\t');
      area.spellcheck = false;
      const hint = fields[kind].map(f=>names[f]).join(' / ');
      form.append(label(hint,area),node('small',messages().format),
        node('small',tr('仅追加新记录。角色标识之间用 | 分隔。','New records only. Separate role IDs with |.')));
      form.onsubmit = e => {
        e.preventDefault();
        if (!valid(c)) return;
        let records;
        try { records = parseDirectory(kind,area.value); }
        catch (err) { return notify(c,err.message === 'limit' ? 'limit' : 'format',true); }
        update(c,kind,[...rows,...records]);
      };
    } else {
      const roles = new Set(row.role_ids || []);
      for (const f of fields[kind]) {
        if (f === 'role_ids') {
          const roleSet = node('fieldset');
          roleSet.append(node('legend',names[f]));
          for (const role of p.roles) roleSet.append(check(nameOf(role),roles.has(role.id),on=>on ? roles.add(role.id) : roles.delete(role.id)));
          if (!p.roles.length) roleSet.append(node('small',tr('未配置角色','No roles configured')));
          form.append(roleSet);
          continue;
        }
        const item = f === 'parent_id' || f === 'department_id'
          ? select([['',f === 'parent_id' ? tr('根部门','Root') : tr('选择部门','Choose a department')],
            ...p.departments.filter(d=>kind !== 'departments' || d.id !== row.id).map(d=>[d.id,nameOf(d)])],row[f] || '')
          : node('input');
        item.name = f;
        item.required = !['parent_id','owner_column','department_column'].includes(f);
        if (item.tagName === 'INPUT') {
          item.autocomplete = 'off';
          item.maxLength = f === 'name' ? 128 : 64;
          item.value = row[f] ?? (f === 'schema' ? 'public' : '');
          item.readOnly = index >= 0 && (f === 'id' || f === 'user_id');
        }
        inputs[f] = item;
        controls.append(label(names[f],item));
        if (f === 'datasource_id') {
          const choices = node('datalist');
          choices.id = 'ea-datasources';
          choices.append(...sources().filter(d=>d.type === 'pg').map(d=>option(String(d.id),d.name)));
          item.setAttribute('list',choices.id);
          controls.append(choices);
        }
      }
      if (kind === 'members' && index < 0) form.append(userLookup(c,inputs.user_id));
      form.append(controls);
      form.onsubmit = e => {
        e.preventDefault();
        const next = Object.fromEntries(Object.entries(inputs).map(([f,input])=>[f,input.value.trim()]));
        if (kind === 'members') next.role_ids = [...roles];
        const copy = rows.slice();
        copy[index < 0 ? copy.length : index] = next;
        update(c,kind,copy);
      };
    }
    const save = node('button',tr('加入草稿','Save to draft'),'primary');
    save.type = 'submit';
    form.append(block('actions',save,button(tr('取消','Cancel'),()=>navigate(c,kind))));
    return form;
  }
  function userLookup(c,input) {
    const query = node('input'), results=block('actions');
    query.type = 'search';
    query.maxLength = 80;
    const search = button(tr('查找','Find'),async()=>{
      if (!valid(c)) return;
      search.disabled = true;
      results.replaceChildren();
      try {
        const params = new URLSearchParams({keyword:query.value.trim(),oidlist:c.workspace});
        const page = await api('/user/pager/1/100?'+params,undefined,'GET',c.controller.signal);
        if (!valid(c) || !search.isConnected) return;
        const users = page.items.filter(item => item.status === 1)
          .map(item=>({...item,id:memberLookupID(item.id)})).filter(item=>item.id);
        for (const user of users) {
          const text = (user.name || user.account) + ' · #' + user.id;
          results.append(button(text,()=>{
            input.value = user.id;
            c.names.set(user.id,user.name || user.account);
            results.replaceChildren();
          }));
        }
        if (!users.length) results.append(node('small',tr('无匹配的启用用户','No active users found')));
      } catch { if (valid(c)) results.append(node('small',tr('查找失败，请核对用户 ID。','Lookup failed. Check the user ID.'))); }
      finally { if (valid(c)) search.disabled = false; }
    });
    return block('lookup',block('actions',label(tr('按账号或姓名查找','Find by name or account'),query),search),results);
  }


  function selection(title, pairs, ids) {
    const box = node('fieldset',undefined,'ea-select');
    const summary = node('legend');
    const update = () => { summary.textContent = title+' · '+ids.size+' / '+pairs.length; };
    const choices = block('choices');
    function render() {
      choices.replaceChildren(...pairs.map(([value,text]) => check(text,ids.has(value),selected=>{
        if (selected) ids.add(value); else ids.delete(value);
        update();
      })));
      update();
    }
    box.append(summary,block('actions',
      button(tr('全选','Select all'),()=>{for (const [v] of pairs) ids.add(v); render();}),
      button(tr('清空','Clear'),()=>{ids.clear();render();})),choices);
    if (!pairs.length) choices.append(node('small',tr('请先添加记录。','Add records first.')));
    else render();
    return box;
  }
  function templates(c) {
    const p = c.state.policy, rows = p.templates || [];
    const edit = index => {
      if (!valid(c) || c.busy || c.locked) return;
      c.editor = {index,kind:'templates'};
      draw(c);
    };
    const header = block('bar',node('h2',tr('授权模板','Access templates')+' · '+rows.length+' / 128'),
      button(tr('新建模板','New template'),()=>edit(-1),'primary'));
    const panel = block('panel',header,
      node('p',tr('模板只定义授权表和行范围。仅创建模板不会授权任何人。编辑后，所有引用它的授权将按新定义重新预览。','Templates describe tables and row scope. They grant no access until assigned. Edits affect every group referencing the template.')));
    const references = id => p.grants.filter(g=>g.template_id===id).length;
    if (c.editor) {
      header.hidden=true;
      const index=c.editor.index, entry=rows[index];
      const form=node('form',undefined,'ea-form');
      const code=node('input'),title=node('input');
      code.value=entry?.id || '';code.name='id';code.readOnly=!!entry;
      title.value=entry?.name || '';title.name='name';
      code.required=title.required=true;
      code.maxLength=64;title.maxLength=128;
      const scope=select(scopes.map(s=>[s,scopeName(s)]),entry?.scope||'self');
      const chosen=new Set(entry?.resource_ids || []);
      const save=node('button',tr('加入草稿','Save to draft'),'primary');
      save.type='submit';
      form.append(block('fields',label(tr('模板标识','Template ID'),code),label(tr('模板名称','Template name'),title)),
        label(tr('行范围','Row scope'),scope),
        selection(tr('目标表','Target tables'),p.resources.map(r=>[r.id,tableName(r)]),chosen));
      if (entry) form.append(node('strong',tr('引用此模板的授权组数 · ','Referencing grant groups · ')+references(entry.id)));
      form.append(block('actions',save,button(tr('取消','Cancel'),()=>navigate(c,'templates'))));
      form.onsubmit=e=>{
        e.preventDefault();
        if (!chosen.size) return notify(c,'templateTables',true);
        const draft=rows.slice();
        draft[index<0?draft.length:index]={id:code.value.trim(),name:title.value.trim(),scope:scope.value,resource_ids:[...chosen]};
        update(c,'templates',draft);
      };
      panel.append(form);
      return panel;
    }
    const values=rows.map((row,i)=>{
      const count=references(row.id);
      const remove=button(tr('移除','Remove'),()=>{
        if (count || !valid(c) || !window.confirm(tr('从草稿移除此模板？','Remove this template from the draft?'))) return;
        update(c,'templates',rows.filter((_,n)=>n!==i));
      },'ea-danger');
      remove.disabled=count>0;
      return [nameOf(row),scopeName(row.scope),row.resource_ids.map(id=>tableName(matchID(p.resources,id))).join(', '),
        count,block('actions',button(tr('编辑','Edit'),()=>edit(i)),remove)];
    });
    panel.append(table([tr('模板','Template'),tr('行范围','Rows'),tr('目标表','Tables'),tr('引用组数','Groups'),tr('操作','Actions')],values,
      tr('还没有模板。先配置隔离表，再创建可复用的范围。','No templates yet. Configure a protected table first.')),
      node('small',tr('已有引用时无法删除模板。请先在批量授权中撤销引用。','Remove all references in Grants before deleting a template.')));
    return panel;
  }
  function grants(c) {
    const p = c.state.policy;
    const kind = select(types.map(t => [t,typeName(t)]),'user');
    const scope = select(scopes.map(s => [s,scopeName(s)]),'self');
    const people = new Set(), chosen = new Set();
    const members = block('recipients');
    kind.onchange = () => {
      people.clear();
      members.replaceChildren(selection(tr('授权对象','Recipients'),recipients(c,kind.value),people));
    };
    kind.onchange();
    const template = select([['',tr('手动选择范围和表','Select rows and tables manually')],...(p.templates||[]).map(row=>[row.id,nameOf(row)])]);
    const manual=selection(tr('目标表','Target tables'),p.resources.map(r=>[r.id,tableName(r)]),chosen);
    const summary=block('panel');
    template.onchange=()=>{
      const row=matchID(p.templates||[],template.value);
      manual.hidden=scope.disabled=!!row;
      summary.hidden=!row;
      if (row) {
        scope.value=row.scope;
        summary.replaceChildren(node('strong',nameOf(row)),node('span',scopeName(row.scope)),
          ...row.resource_ids.map(id=>node('span',tableName(matchID(p.resources,id)))));
      }
    };
    template.onchange();
    function add() {
      if (!valid(c)) return;
      if (!people.size || (!template.value && !chosen.size)) return notify(c,'empty',true);
      const proposed = structuredClone(p.grants);
      for (const ref of people) {
        if (template.value) {
          if (!proposed.some(g=>g.subject_type===kind.value && g.subject_id===ref && g.template_id===template.value))
            proposed.push({subject_type:kind.value,subject_id:ref,template_id:template.value});
          continue;
        }
        const existing = proposed.find(g => g.subject_type === kind.value && g.subject_id === ref && g.scope === scope.value);
        if (existing) existing.resource_ids = [...new Set([...existing.resource_ids,...chosen])];
        else proposed.push({subject_type:kind.value,subject_id:ref,scope:scope.value,resource_ids:[...chosen]});
      }
      update(c,'grants',proposed);
    }
    const controls = block('panel',
      label(tr('使用模板','Apply a template'),template),
      block('fields',label(tr('按什么选人','Select recipients by'),kind),label(tr('每位员工能看哪些行','Rows each recipient can see'),scope)),
      node('p',tr('选人决定授权给谁。行范围按每位员工自己的归属部门计算。同一人同一张表只能有一种范围。','Recipient selection and row scope are separate. Scope uses each employee’s own department. One scope per user and table.')),
      block('split',members,block('stack',manual,summary)),
      block('actions',button(tr('加入授权草稿','Add grants to draft'),add,'primary')));
    const rows = p.grants.map((item,i) => {
      const g=resolvedGrant(p,item);
      const who = recipients(c,g.subject_type).find(([v])=>v === g.subject_id)[1];
      const names = g.resource_ids.map(id => tableName(matchID(p.resources,id)));
      const remove = () => {
        if (valid(c) && window.confirm(tr('从草稿移除整组授权？其他匹配的授权仍可能有效，请查看预览。','Remove the entire grant group? Other matching grants may remain. Check the preview.')))
          update(c,'grants',p.grants.filter((_,n)=>n!==i));
      };
      const targets = block('targets');
      if (g.template_id) targets.append(node('strong',tr('模板 · ','Template · ')+nameOf(matchID(p.templates,g.template_id))));
      for (const [n,text] of names.entries()) {
        if (g.template_id) { targets.append(node('span',text)); continue; }
        const revokeOne = () => {
          if (names.length === 1) return remove();
          if (!valid(c) || !window.confirm(tr('从这组授权中撤下该表？','Remove this table from the group?'))) return;
          const next = structuredClone(p.grants);
          next[i].resource_ids.splice(n,1);
          update(c,'grants',next);
        };
        targets.append(block('actions',node('span',text),button(tr('撤下','Remove'),revokeOne,'ea-danger')));
      }
      return [typeName(g.subject_type)+' · '+who,scopeName(g.scope),targets,button(tr('撤销整组','Revoke group'),remove,'ea-danger')];
    });
    return block('stack',controls,block('panel',node('h2',tr('授权草稿','Draft grants')+' · '+p.grants.length),
      node('p',tr('撤销须经预览和提交才生效。角色或部门重叠时，请复核实际可见范围。','Revocations take effect after review and apply. Check overlapping role and department grants.')),
      table([tr('对象','Recipient'),tr('行范围','Rows'),tr('表','Tables'),tr('操作','Actions')],rows,
        tr('无授权。若提交此状态，整个工作空间内的问数都会被拒绝。','No grants. Applying this policy denies all Q&A in the workspace.'))));
  }
  async function preview(c) {
    if (!valid(c) || !c.state || c.busy || c.locked || c.editor) return;
    const {issue,expected,pair} = reviewDraft(c.state);
    if (issue) {
      notify(c,issue,true);
      if (pair) c.notice.append(node('strong',' · '+pair));
      return;
    }
    const snapshot = JSON.stringify({revision:c.state.revision,policy:c.state.policy});
    c.busy = true;
    c.kind = 'preview';
    c.preview = null;
    draw(c,'working');
    try {
      const result = await api(route+'/preview',JSON.parse(snapshot),'POST',c.controller.signal);
      if (!valid(c)) return;
      c.busy = false;
      if (!isPreview(result,c.state,expected) || snapshot !== JSON.stringify(c.state)) {
        c.locked = true;
        return draw(c,'malformed',true);
      }
      c.preview = {snapshot,result};
      draw(c);
    } catch(e) { failure(c,e); }
  }
  async function commit(c,proof) {
    if (!valid(c) || c.busy || c.locked || proof !== c.preview || !proof || c.kind !== 'preview') return;
    if (!proof.confirmed) return notify(c,'confirm',true);
    if (JSON.stringify(c.state) !== proof.snapshot) return failure(c,{status:409});
    c.busy = true;
    c.preview = null;
    draw(c,'saving');
    try {
      const next = await api(route+'/commit',{...JSON.parse(proof.snapshot),digest:proof.result.digest,
        confirm_workspace_lock:true},'POST',c.controller.signal);
      if (!valid(c)) return;
      if (!isState(next) || next.revision <= c.state.revision) return failure(c,{},true);
      c.state = {revision:next.revision,policy:next.policy};
      c.retest=enterpriseRetest(proof.result.effects||[],next.revision);
      c.busy = c.dirty = false;
      c.kind = 'grants';
      draw(c,'saved');
    } catch(e) { failure(c,e,true); }
  }
  function review(c) {
    const proof = c.preview, result=proof.result, p=c.state.policy;
    const rows = result.decisions.map(d => [
      staffName(c,matchID(p.members,d.user_id)),tableName(matchID(p.resources,d.resource_id)),scopeName(d.scope),d.value_count
    ]);
    const submit = button(tr('确认提交','Apply policy'),()=>commit(c,proof),'primary');
    submit.disabled = true;
    const confirm = check(tr('我已核对当前工作空间和预览结果。同意按默认拒绝策略执行，撤销全部授权后也不退出管控。','I reviewed this workspace and the preview. I accept default denial, even after all grants are revoked.'),
      false,on=>{proof.confirmed=on;submit.disabled=!on;});
    const labels={added:tr('新增','Added'),changed:tr('变更','Changed'),removed:tr('撤回','Revoked')};
    const totals={added:0,changed:0,removed:0};
    const scopeText=(scope,count)=>scope ? scopeName(scope)+' · '+count : '—';
    const changes=result.changes.map(item=>{
      totals[item.change]++;
      const member=matchID(p.members,item.user_id);
      const resource=matchID(p.resources,item.resource_id);
      return [labels[item.change],member?staffName(c,member):'#'+item.user_id,resource?tableName(resource):item.resource_id,
        scopeText(item.before_scope,item.before_count),scopeText(item.after_scope,item.after_count)];
    });
    const summary=Object.keys(totals).map(k=>labels[k]+' '+totals[k]).join(' · ');
    const impact=block('stack',node('h2',tr('影响员工 ','Affected staff ')+result.affected_users+' · '+summary),
      node('small',tr('范围和键数相同也可能有变化，如部门调动或绑定更新。变更清单只列范围和键数，不展示实际键值。','A transfer or binding change may keep the same scope and key count. Only scope and counts are shown.')),
      table([tr('变化','Change'),tr('员工','Staff'),tr('表','Table'),tr('调整前','Before'),tr('调整后','After')],changes,tr('有效授权无变化。','No changes to effective grants.')));
    const changed = node('h2',tr('有效授权 ','Effective decisions ')+rows.length);
    const effects=result.effects||[];
    const states={
      same:tr('未变化','Unchanged'),transfer:tr('转岗','Transfer'),added:labels.added,revoked:labels.removed,
      expanded:tr('扩大','Wider'),narrowed:tr('收窄','Narrower'),review:tr('需人工核对','Manual review')
    };
    const summaryRows=effects.map(e=>{
      const d=result.decisions.find(row=>row.user_id===e.user_id&&row.resource_id===e.resource_id);
      const paths=d?sourcePath(p,d):[];
      const routes=paths.map(path=>[
        typeName(path.kind),path.path.length?path.path.join(' → '):path.subject,path.template
      ].filter(Boolean).join(' · '));
      return [states[e.state]||states.review,'#'+e.user_id+' → '+e.resource_id,
        routes.join(' / ')||'—','−'+e.lost+' / +'+e.gained,
        '#'+e.datasource_id+(e.binding_confirmed?' ✓':' ?'),(e.own_cards||[]).join(', ')||'—'];
    });
    const transfer=block('stack',node('h2',tr('转岗与权限来源','Transfers and grant paths')),
      node('small',tr('减少和新增按授权键计数。仅列本人前 128 张卡片中同数据源的待复测引用，其他私有看板、历史导出和独立 MCP 服务请单独核对。','Counts are scope keys. Only your first 128 cards can supply same-source leads. Check private dashboards, exports and direct MCP separately.')),
      table([tr('判断','Impact'),tr('员工与资源','Staff and resource'),tr('来源及部门继承','Grant and inherited departments'),tr('减少 / 新增','Lost / gained'),tr('问数绑定','Q&A binding'),tr('本人看板 / 卡片','My board / card')],summaryRows,'—'));
    return block('panel',impact,transfer,changed,node('p',tr('匹配键数表示允许的员工或部门键数量，并非业务行数。预览十分钟有效。','Key count refers to employee or department keys, not database rows. Preview expires in ten minutes.')),
      table([tr('员工','Staff'),tr('表','Table'),tr('行范围','Rows'),tr('匹配键数','Keys')],rows,
        tr('当前预览没有任何有效授权。提交后所有成员及管理员都无法问数。','No effective grants. Applying will deny Q&A for everyone, including administrators.')),
      confirm,block('actions',submit,button(tr('返回编辑','Back to edit'),()=>navigate(c,'grants'))));
  }
  function draw(c,message='',error=false) {
    if (!valid(c)) return;
    root.replaceChildren();
    const frame = block('wrap');
    root.append(frame);
    const status = c.state ? (c.state.revision > 0 ? tr('已管控 · 默认拒绝','Managed · Default deny') : tr('尚未启用','Inactive')) : '';
    const refresh=button(tr('重新读取','Reload'),()=>{
      if (!valid(c) || c.busy) return;
      if ((c.dirty || c.editor) && !window.confirm(tr('重新读取会丢弃本地草稿，继续？','Reload and discard local edits?'))) return;
      return show();
    });
    refresh.disabled = c.busy;
    frame.append(block('bar',block('title',node('small',tr('当前工作空间 · ','Workspace · ')+c.label+' (#'+c.workspace+')'),
      node('h1',tr('企业数据权限中心','Enterprise data access'))),block('actions',node('strong',status,'ea-badge'),refresh)));
    frame.append(block('warning',node('strong',tr('仅在独立隔离工作空间使用','Use a dedicated, isolated workspace')),
      node('p',tr('首次提交后默认拒绝。未获授权的成员、管理员和表均无法问数。清空授权也不会退出管控。','First apply enables default denial. Unassigned members, administrators and tables cannot use Q&A. Removing all grants keeps controls active.')),
      node('small',tr('仅支持本空间 PostgreSQL 单表问数。文件及嵌入查询不受支持，直连 MCP 须另行授权。','Only single-table PostgreSQL Q&A in this workspace. Files and embeds are unsupported. Direct MCP access requires separate controls.'))));
    c.notice=node('p');
    c.notice.tabIndex=-1;
    c.notice.setAttribute('role','status');
    if (c.state) {
      const tabs=block('tabs');
      for (const [kind,title] of Object.entries(kinds())) {
        if (kind === 'preview') continue;
        const tab=button(title+' · '+(c.state.policy[kind]||[]).length,()=>navigate(c,kind));
        if (c.kind===kind) tab.setAttribute('aria-current','page');
        tab.disabled=Boolean(c.busy || c.locked || c.editor);
        tabs.append(tab);
      }
      const inspect = button(kinds().preview,()=>preview(c),'primary');
      inspect.disabled = Boolean(c.busy || c.locked || c.editor);
      const rev=tr('版本 ','Revision ')+c.state.revision+(c.dirty ? tr(' · 未提交',' · Unsaved') : '');
      frame.append(tabs,block('bar',node('strong',rev),inspect));
    }
    if(c.retest?.cases.length&&!c.busy&&!c.dirty&&!c.locked){
      frame.append(node('p',tr('已按变更列出待复测项。请独立填写预期，草稿不能作为通过证明。','Review the affected cases and independently define expectations. Drafts do not prove verification.')),
        button(tr('下载复测草稿','Download retest draft'),()=>{
          if(!valid(c)||c.busy||c.locked||c.dirty||c.state.revision!==c.retest.revision)return;
          const url=URL.createObjectURL(new Blob([JSON.stringify(c.retest,null,2)],{type:'application/json'}));
          const a=document.createElement('a');a.href=url;a.download='agentsql-qa-retest.json';a.click();setTimeout(()=>URL.revokeObjectURL(url),1000);
        }));
    }
    frame.append(c.notice);
    if (!c.locked && !c.busy && c.state) {
      if (c.kind === 'preview' && c.preview) frame.append(review(c));
      else if (c.kind === 'templates') frame.append(templates(c));
      else if (c.kind === 'grants') frame.append(grants(c));
      else if (c.kind !== 'preview') frame.append(directory(c));
    }
    notify(c,message,error);
  }
  function translate() {
    const c=context;
    if (!c || !valid(c)) return;
    if (c.preview) c.preview.confirmed=false;
    const saved=[...root.querySelectorAll('input:not([type=checkbox]),textarea,select')].map(el=>el.value);
    const selected=[...root.querySelectorAll('input[type=checkbox]')].map(el=>el.checked);
    draw(c,c.message,c.error);
    if (c.kind==='preview') return;
    root.querySelectorAll('input:not([type=checkbox]),textarea,select').forEach((el,i)=>{
      if (saved[i]!==undefined) { el.value=saved[i];el.onchange?.(); }
    });
    root.querySelectorAll('input[type=checkbox]').forEach((el,i)=>{
      if (selected[i]!==undefined) { el.checked=selected[i];el.onchange?.(); }
    });
  }
  return {show,hide,setAdmin,language:translate,visible:()=>Boolean(context)};
}

export function sourcePath(policy,decision){
  const member=matchID(policy.members,decision.user_id);
  if(!member)return [];
  const chain=[];
  for(let id=member.department_id;id&&chain.length<16;id=matchID(policy.departments,id)?.parent_id)chain.push(id);
  const via=[];
  for(const original of policy.grants){
    const grant=resolvedGrant(policy,original);
    if(!grant.resource_ids.includes(decision.resource_id)||grant.scope!==decision.scope)continue;
    const key=grant.subject_id;
    if(grant.subject_type==='user'?key===member.user_id:
      grant.subject_type==='role'?member.role_ids.includes(key):
      grant.subject_type==='department'?member.department_id===key:chain.includes(key)){
      via.push({kind:grant.subject_type,subject:key,path:grant.subject_type==='subtree'?chain.slice(0,chain.indexOf(key)+1):[],template:grant.template_id});
    }
  }
  return via;
}

export function enterpriseRetest(effects,revision){
  return {format:'agentsql-retest-draft-v1',database:'postgres',revision,status:'pending',
    cases:effects.filter(e=>e.state!=='same').map((e,i)=>({
      case:'case-'+String(i+1).padStart(3,'0'),
      impact:['added','revoked','transfer','expanded','narrowed'].includes(e.state)?e.state:'review',
      channels:['qa',...(e.own_cards?.length?['bi']:[])],phases:['query','restricted','reopen','revoked','revoked_reopen'],expected:null
    })),manual_review:['mcp','other_private_boards','historical_exports']};
}
