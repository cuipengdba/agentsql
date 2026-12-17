// Rules for the providers offered in the native form. Keep in sync with validateModelConfig.
export function tokenLimitValid(raw) {
  const value = Number(raw);
  return String(raw).trim() !== '' && Number.isInteger(value) &&
    (value === 0 || (value >= 128 && value <= 16384));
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

export function modelIssue(error, operation) {
  const status = error?.status;
  if (status === 401) return 'modelsLoginAgain';
  if (status === 403) return 'modelsForbidden';
  if (status === 409) return 'modelsConflict';
  if (status === 422) return 'modelsInvalid';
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
  if (!status || status === 502 || status === 504) {
    return operation === 'save' ? 'modelsSaveUnknown' : 'modelsNetwork';
  }
  return 'modelsServiceFailed';
}
