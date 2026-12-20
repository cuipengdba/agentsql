// Rules for the providers offered in the native form. Keep in sync with validateModelConfig.
export function modelSupplierRules(supplier) {
  const id = String(supplier);
  return {maxTemperature:['1','4','5','7'].includes(id) ? 2 : 1,
    minTokens:id === '5' ? 1 : 128, maxTokens:id === '5' ? 32768 : 16384};
}

export function tokenLimitValid(raw, supplier) {
  const {minTokens, maxTokens} = modelSupplierRules(supplier);
  const value = Number(raw);
  return String(raw).trim() !== '' && Number.isInteger(value) &&
    (value === 0 || (value >= minTokens && value <= maxTokens));
}

// A hint for the editor only. The server independently validates the endpoint.
export function modelAddressValid(raw, allowHTTP = false) {
  const address = raw.trim();
  if (!/^https?:\/\//i.test(address) || /[\\?#\s]/.test(address)) return false;
  try {
    const u = new URL(address);
    if (u.username || u.password || !u.hostname || u.port === '0') return false;
    return u.protocol === 'https:' || allowHTTP || u.hostname === 'localhost' ||
      u.hostname === '[::1]' || /^127\./.test(u.hostname);
  } catch {
    return false;
  }
}

export function isModelRequest(path) {
  return /^\/(?:agentsql\/models?(?:\/|$)|system\/aimodel(?:\/|$)|system\/workspace\/[0-9]+\/model$)/.test(path);
}

export function discoveryIssue(code) {
  switch (code) {
    case 'address': return 'modelsDiscoverAddress';
    case 'credentials': return 'modelsDiscoverCredentials';
    case 'unsupported': return 'modelsDiscoverUnsupported';
    case 'timeout': return 'modelsDiscoverTimeout';
    case 'invalid': return 'modelsDiscoverInvalid';
    default: return 'modelsDiscoveryFailed';
  }
}

export function modelIssue(error, operation) {
  const status = error?.status;
  if (status === 401) return 'modelsLoginAgain';
  if (status === 403) return 'modelsForbidden';
  if (status === 409) return 'modelsConflict';
  if (status === 400 || status === 422) return 'modelsInvalid';
  if (status === 404) return 'modelsGone';
  if (status === 429) return 'modelsBusy';
  if (operation === 'check' && status === 502) {
    switch (error.reason) {
      case 'credentials': return 'modelsCheckKey';
      case 'endpoint': return 'modelsCheckAddress';
      case 'network': return 'modelsCheckNetwork';
      case 'timeout': return 'modelsCheckTimeout';
      case 'quota': return 'modelsCheckQuota';
      case 'format': return 'modelsCheckFormat';
      default: return 'modelsProbeFailed';
    }
  }
  if (operation === 'save' && (!status || status === 408 || status >= 500)) return 'modelsSaveUnknown';
  if (!status || status === 408 || status === 502 || status === 504) return 'modelsNetwork';
  return 'modelsServiceFailed';
}
