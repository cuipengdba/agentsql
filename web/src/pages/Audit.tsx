import { currentLocale } from "@/i18n/locale";
import { ArrowLeftOutlined, DownloadOutlined, FileExcelOutlined, FilePdfOutlined, FileZipOutlined, ReloadOutlined } from "@ant-design/icons";
import { Alert, Button, Pagination, Space, Tooltip, Typography, message } from "antd";
import axios from "axios";
import { useCallback, useEffect, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";

import { auditExportFilename, exportAudit, listAudit, type AuditExportFormat } from "@/api/audit";
import type { AuditView } from "@/api/types";
import { PageContainer } from "@/components/PageContainer";

import { AuditDetailDrawer } from "./audit/AuditDetailDrawer";
import { AuditFilters, type AppliedAuditQuery } from "./audit/AuditFilters";
import { AuditTable } from "./audit/AuditTable";

function safeTotal(value: number): number {
  return Number.isFinite(value) && value >= 0 ? value : 0;
}

async function exportErrorMessage(error: unknown): Promise<string> {
  if (!axios.isAxiosError(error)) return "";
  const data: unknown = error.response?.data;
  if (data instanceof Blob) {
    try {
      const payload: unknown = JSON.parse(await data.text());
      if (typeof payload === "object" && payload !== null) {
        const msg = (payload as Record<string, unknown>).msg;
        return typeof msg === "string" ? msg : "";
      }
    } catch {
      return "";
    }
  }
  if (typeof data === "object" && data !== null) {
    const msg = (data as Record<string, unknown>).msg;
    return typeof msg === "string" ? msg : "";
  }
  return "";
}

function downloadBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = filename;
  anchor.style.display = "none";
  document.body.appendChild(anchor);
  try {
    anchor.click();
  } finally {
    document.body.removeChild(anchor);
    URL.revokeObjectURL(url);
  }
}

export function Audit() {
  const [searchParams] = useSearchParams();
  const agentID = searchParams.get("agent_id") || undefined;
  const taskGrantID = searchParams.get("task_grant_id") || undefined;
  const action = searchParams.get("action") || undefined;
  return <AuditList key={JSON.stringify([agentID, taskGrantID, action])} agentID={agentID} taskGrantID={taskGrantID} action={action} />;
}

function AuditList({ agentID, taskGrantID, action }: { agentID?: string; taskGrantID?: string; action?: string }) {
  const [searchParams] = useSearchParams();
  const navigate = useNavigate();
  const focusParam = searchParams.get("focus");
  const [appliedFilters, setAppliedFilters] = useState<AppliedAuditQuery>({ agent_id: agentID, task_grant_id: taskGrantID, action });
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [list, setList] = useState<AuditView[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);
  const [queryVersion, setQueryVersion] = useState(0);
  const [exporting, setExporting] = useState<AuditExportFormat | null>(null);
  const [selected, setSelected] = useState<AuditView | null>(null);
  const [focusStatus, setFocusStatus] = useState<"idle" | "searching" | "invalid" | "not-found" | "failed" | "found">("idle");
  const mountedRef = useRef(true);
  const controllerRef = useRef<AbortController | null>(null);
  const requestSequenceRef = useRef(0);
  const focusControllerRef = useRef<AbortController | null>(null);
  const focusSequenceRef = useRef(0);

  const loadPage = useCallback(async () => {
    controllerRef.current?.abort();
    const controller = new AbortController();
    const sequence = requestSequenceRef.current + 1;
    requestSequenceRef.current = sequence;
    controllerRef.current = controller;
    setLoading(true);
    setFailed(false);
    try {
      const response = await listAudit({ ...appliedFilters, page, page_size: pageSize }, controller.signal);
      if (!mountedRef.current || controller.signal.aborted || requestSequenceRef.current !== sequence) return;
      setList((response.list || []).slice(0, pageSize));
      setTotal(safeTotal(response.total));
    } catch {
      if (!controller.signal.aborted && mountedRef.current && requestSequenceRef.current === sequence) setFailed(true);
    } finally {
      if (controllerRef.current === controller) {
        controllerRef.current = null;
        if (mountedRef.current) setLoading(false);
      }
    }
  }, [appliedFilters, page, pageSize, queryVersion]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      controllerRef.current?.abort();
      controllerRef.current = null;
      requestSequenceRef.current += 1;
      focusControllerRef.current?.abort();
      focusControllerRef.current = null;
      focusSequenceRef.current += 1;
    };
  }, []);

  useEffect(() => {
    void loadPage();
    return () => controllerRef.current?.abort();
  }, [loadPage]);

  useEffect(() => {
    focusControllerRef.current?.abort();
    focusControllerRef.current = null;
    focusSequenceRef.current += 1;

    if (focusParam === null) {
      setFocusStatus("idle");
      return;
    }
    if (!/^[1-9]\d*$/.test(focusParam)) {
      setFocusStatus("invalid");
      return;
    }

    const focusID = Number(focusParam);
    if (!Number.isSafeInteger(focusID)) {
      setFocusStatus("invalid");
      return;
    }

    const controller = new AbortController();
    const sequence = focusSequenceRef.current + 1;
    focusSequenceRef.current = sequence;
    focusControllerRef.current = controller;
    setFocusStatus("searching");

    const locateFocusedAudit = async () => {
      const scanPageSize = 100;
      let scanPage = 1;
      let scanPages = 1;
      try {
        while (scanPage <= scanPages) {
          const response = await listAudit({ page: scanPage, page_size: scanPageSize }, controller.signal);
          if (!mountedRef.current || controller.signal.aborted || focusSequenceRef.current !== sequence) return;

          const records = Array.isArray(response.list) ? response.list : [];
          const recordIndex = records.findIndex((record) => record.id === focusID);
          if (recordIndex >= 0) {
            const targetPage = Math.floor(((scanPage - 1) * scanPageSize + recordIndex) / pageSize) + 1;
            setPage(targetPage);
            setSelected(records[recordIndex]);
            setFocusStatus("found");
            return;
          }

          scanPages = Math.max(1, Math.ceil(safeTotal(response.total) / scanPageSize));
          scanPage += 1;
        }
        setFocusStatus("not-found");
      } catch {
        if (!controller.signal.aborted && mountedRef.current && focusSequenceRef.current === sequence) {
          setFocusStatus("failed");
        }
      } finally {
        if (focusControllerRef.current === controller) focusControllerRef.current = null;
      }
    };

    void locateFocusedAudit();
    return () => controller.abort();
  }, [focusParam, pageSize]);

  const applyFilters = useCallback((query: AppliedAuditQuery) => {
    setAppliedFilters(query);
    setPage(1);
    setQueryVersion((value) => value + 1);
  }, []);

  const refresh = useCallback(() => {
    setQueryVersion((value) => value + 1);
  }, []);

  const changePage = (nextPage: number, nextPageSize: number) => {
    if (nextPageSize !== pageSize) {
      setPageSize(nextPageSize);
      setPage(1);
      return;
    }
    setPage(nextPage);
  };

  const evidenceFrom = Date.parse(appliedFilters.time_start || "");
  const evidenceUntil = Date.parse(appliedFilters.time_end || "");
  const evidenceAvailable = evidenceFrom < evidenceUntil && evidenceUntil <= Date.now() &&
    evidenceUntil - evidenceFrom <= 24 * 60 * 60 * 1000 &&
    Object.entries(appliedFilters).every(([key, value]) => !value || key === "time_start" || key === "time_end");

  const handleExport = async (format: AuditExportFormat) => {
    if (exporting !== null || (format === "evidence" && !evidenceAvailable)) return;
    setExporting(format);
    try {
      const blob = await exportAudit(appliedFilters, format);
      if (!mountedRef.current) return;
      downloadBlob(blob, auditExportFilename(format));
      void message.success(format === "evidence" ? "审计证据包已开始下载" : `审计 ${format.toUpperCase()} 已开始下载`);
    } catch (error: unknown) {
      if (!mountedRef.current) return;
      const errorMessage = await exportErrorMessage(error);
      const exceedsLimit = axios.isAxiosError(error) && (
        error.response?.status === 422 || /(?:exceeds?|limit).*10000|10000.*(?:exceeds?|limit)/i.test(errorMessage)
      );
      if (exceedsLimit) {
        void message.warning("导出上限 1 万行，请缩小时间范围或增加筛选条件");
      } else {
        void message.error("导出失败，请稍后重试");
      }
    } finally {
      if (mountedRef.current) setExporting(null);
    }
  };

  const toolbar = (
    <div className="audit-toolbar">
      <Space size={12}>
        <Typography.Text>共 <strong className="mono-text">{safeTotal(total).toLocaleString(currentLocale())}</strong> 条</Typography.Text>
        <Tooltip title="按当前筛选刷新">
          <Button icon={<ReloadOutlined />} loading={loading} onClick={refresh}>刷新</Button>
        </Tooltip>
      </Space>
      <Space wrap>
        <Button
          icon={<DownloadOutlined />}
          loading={exporting === "jsonl"}
          disabled={exporting !== null}
          onClick={() => void handleExport("jsonl")}
        >
          导出 JSONL
        </Button>
        <Button
          icon={<FileExcelOutlined />}
          loading={exporting === "csv"}
          disabled={exporting !== null}
          onClick={() => void handleExport("csv")}
        >
          导出 CSV
        </Button>
        <Button
          icon={<FilePdfOutlined />}
          loading={exporting === "pdf"}
          disabled={exporting !== null}
          onClick={() => void handleExport("pdf")}
        >
          导出 PDF
        </Button>
        <Button
          icon={<FileZipOutlined />}
          loading={exporting === "archive"}
          disabled={exporting !== null}
          onClick={() => void handleExport("archive")}
        >
          导出归档
        </Button>
        <Tooltip title="选择不超过 24 小时的已结束时间范围，并清除其他筛选">
          <span>
            <Button icon={<FileZipOutlined />} loading={exporting === "evidence"}
              disabled={exporting !== null || !evidenceAvailable} onClick={() => void handleExport("evidence")}>
              导出证据包
            </Button>
          </span>
        </Tooltip>
      </Space>
    </div>
  );

  return (
    <PageContainer
      title="审计"
      subtitle="追溯数据库访问与管理操作的完整证据链"
      extra={focusParam !== null ? (
        <Button icon={<ArrowLeftOutlined />} onClick={() => navigate("/playground")}>返回演示台</Button>
      ) : undefined}
    >
      <AuditFilters onApply={(filters) => applyFilters({ ...filters, action })} agentID={agentID} taskGrantID={taskGrantID} />
      {(agentID || action) && <Alert className="audit-focus-alert" type="info" showIcon
        message={agentID ? <Space><span>当前 Agent</span><code>{agentID}</code></Space> : action === "agent_access_ceiling_update" ? "工作空间权限上限变更" : action}
        action={<Button size="small" onClick={() => navigate("/audit")}>查看全部审计</Button>} />}
      {appliedFilters.task_grant_id ? <Alert className="audit-focus-alert" type="info" showIcon
        message={`正在查看任务授权 ${appliedFilters.task_grant_id} 的关联审计`}
        action={<Button size="small" onClick={() => { setAppliedFilters({}); setPage(1); navigate("/audit"); }}>清除授权筛选</Button>} /> : null}
      {focusStatus === "searching" ? (
        <Alert className="audit-focus-alert" type="info" showIcon message={`正在定位审计记录 #${focusParam}…`} />
      ) : focusStatus === "invalid" ? (
        <Alert className="audit-focus-alert" type="warning" showIcon message="审计定位参数无效" description="focus 必须是正整数审计 ID，已显示默认审计列表。" />
      ) : focusStatus === "not-found" ? (
        <Alert className="audit-focus-alert" type="warning" showIcon message={`未找到审计记录 #${focusParam}`} description="该记录可能已不在当前审计数据中，你仍可浏览或筛选下方列表。" />
      ) : focusStatus === "failed" ? (
        <Alert className="audit-focus-alert" type="warning" showIcon message={`暂时无法定位审计记录 #${focusParam}`} description="审计列表仍可正常使用，请稍后刷新重试。" />
      ) : null}
      {toolbar}
      {failed && list.length > 0 ? (
        <Alert className="audit-inline-error" type="error" showIcon message="当前页刷新失败，已保留上次结果" action={<Button size="small" onClick={refresh}>重试</Button>} />
      ) : null}
      <AuditTable list={list} loading={loading} failed={failed} onView={setSelected} onRetry={refresh} />
      <div className="audit-pagination">
        <Pagination
          current={page}
          pageSize={pageSize}
          total={safeTotal(total)}
          pageSizeOptions={[20, 50, 100]}
          showSizeChanger
          showQuickJumper
          showTotal={(value) => `共 ${safeTotal(value).toLocaleString(currentLocale())} 条`}
          onChange={changePage}
        />
      </div>
      <AuditDetailDrawer record={selected} open={selected !== null} onClose={() => setSelected(null)} />
    </PageContainer>
  );
}
