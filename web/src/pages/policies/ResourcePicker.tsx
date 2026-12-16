import { Button, Pagination, Select } from "antd";
import { useState } from "react";

import { localeText, useLocaleStore } from "@/i18n/locale";

import type { ResourcePage } from "./paging";

type Row = { id: string };

export function PageControls<T extends Row>({ resource, disabled, compact = false }: {
  resource: ResourcePage<T>;
  disabled: boolean;
  compact?: boolean;
}) {
  const locale = useLocaleStore(state => state.locale);
  const { data, text, status } = resource.state;
  if (status === "loading") return <span role="status">加载中…</span>;
  if (!data) return null;
  const filtered = Boolean(text.trim());
  const label = filtered
    ? localeText("匹配", "Matches", locale)
    : localeText("总数", "Total", locale);
  return <div className="cfg-resource-pages">
    <span role="status">{label} {data.total}</span>
    {data.total > data.page_size && <Pagination size="small" simple={compact}
      current={data.page} pageSize={data.page_size} total={data.total}
      showQuickJumper={!compact} showSizeChanger={false} disabled={disabled}
      onChange={next => void resource.goTo(next)} />}
  </div>;
}

export function PageError<T extends Row>({ resource, disabled, failure }: {
  resource: ResourcePage<T>;
  disabled: boolean;
  failure: string;
}) {
  const { status } = resource.state;
  if (status !== "failed" && status !== "tooLong") return null;
  return <div className="cfg-resource-error" role="alert">
    {status === "tooLong" ? "搜索内容最多 128 个字符" : failure}
    {status === "failed" && <Button disabled={disabled} size="small" onClick={() => void resource.refresh()}>重试</Button>}
  </div>;
}

export function ResourcePicker<T extends Row>({ title, resource, selected, label, onChange, disabled, placeholder, failure }: {
  title: string;
  resource: ResourcePage<T>;
  selected: T | undefined;
  label: (row: T) => string;
  onChange: (item: T | undefined) => void;
  disabled: boolean;
  placeholder: string;
  failure: string;
}) {
  const [open, setOpen] = useState(false);
  const { text, data, status } = resource.state;
  const locale = useLocaleStore(state => state.locale);
  const hint = localeText("按名称或 ID 搜索", "Search by name or ID", locale);
  const noOptions = status === "loading" ? "加载中…" : status === "failed" ? failure
    : status === "tooLong" ? "搜索内容最多 128 个字符"
    : text.trim() ? "没有匹配的选项" : "暂无可选项";
  return <div className="cfg-resource-picker">
    <div className="cfg-resource-heading">
      <strong>{title}</strong>
      <PageControls resource={resource} disabled={disabled} compact />
    </div>
    <Select<string> className="cfg-scope-select" disabled={disabled}
      title={hint} aria-label={title + " · " + hint} placeholder={placeholder}
      allowClear showSearch filterOption={false} loading={status === "loading"}
      searchValue={open ? text : ""} onDropdownVisibleChange={setOpen}
      onSearch={value => void resource.search(value)} notFoundContent={noOptions}
      value={selected?.id} labelRender={() => selected && label(selected)}
      options={data?.list.map(row => ({ value: row.id, label: label(row), title: row.id })) ?? []}
      onChange={id => {
        const item = data?.list.find(row => row.id === id);
        if (id && !item) return;
        // Clearing the open search must not discard the current scope's drafts.
        if (!id && open && text) return;
        onChange(item);
        if (text) void resource.search("");
      }} />
    {!!text && !open && <div className="cfg-resource-filter">
      <span data-no-translate title={text}>{text}</span>
      <Button size="small" type="link" disabled={disabled} onClick={() => void resource.search("")}>清除筛选</Button>
    </div>}
    <PageError resource={resource} disabled={disabled} failure={failure} />
  </div>;
}
