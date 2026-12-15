import { request } from "./client";

export interface DataTag {
  key: string;
  display_name: string;
}

export interface TaggedPolicyColumn {
  policy_id: string;
  column_ordinal: number;
  column_name: string;
  metadata_current: boolean;
}

export interface TaggedPolicyRestriction {
  policy_id: string;
  object_name: string;
  agent_id: string;
  datasource_id: string;
  policy_revision: number;
  remove_columns: string[];
  retain_columns: string[];
  digest: string;
  applied_revision?: number;
}

export function listDataTags(signal?: AbortSignal): Promise<DataTag[]> {
  return request({ method: "GET", url: "/data-tags", signal });
}

export function createDataTag(data: DataTag): Promise<DataTag> {
  return request({ method: "POST", url: "/data-tags", data });
}

const tagPath = (key: string) => "/data-tags/" + encodeURIComponent(key);

export function listTaggedColumns(key: string, policyId: string, signal?: AbortSignal): Promise<TaggedPolicyColumn[]> {
  return request({ method: "GET", url: tagPath(key) + "/columns", params: { policy_id: policyId }, signal });
}

export function attachDataTag(key: string, policy: string, ordinal: number, revision: number): Promise<TaggedPolicyColumn> {
  return request({ method: "POST", url: tagPath(key) + "/columns",
    data: { policy_id: policy, column_ordinal: ordinal, policy_revision: revision } });
}

const restrictionPath = (key: string, policy: string) =>
  tagPath(key) + "/policies/" + encodeURIComponent(policy) + "/restriction";

export function previewTagRestriction(key: string, policy: string): Promise<TaggedPolicyRestriction> {
  return request({ method: "GET", url: restrictionPath(key, policy) });
}

export function applyTagRestriction(key: string, policy: string, digest: string): Promise<TaggedPolicyRestriction> {
  return request({ method: "POST", url: restrictionPath(key, policy), data: { digest } });
}
