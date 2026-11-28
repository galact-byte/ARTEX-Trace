async function inspectWebFlow(page, input) {
  const browser = page.context().browser();
  if (!browser) throw new Error('The configured executor cannot create isolated browser contexts');
  const origin = new URL(input.base_url).origin;
  const active = new Set();
  const closing = new Map();
  const closeContext = context => {
    if (!closing.has(context)) closing.set(context, context.close());
    return closing.get(context);
  };
  let expired = false;
  const timer = setTimeout(() => {
    expired = true;
    for (const context of active) closeContext(context).catch(() => {});
  }, input.run_timeout_ms);
  const identities = [];
  let remainingBodyBytes = 2097152;
  const readBody = async (response, record) => {
    let timeout;
    try {
      record.response_headers = await response.allHeaders?.() ?? response.headers();
      if (Number(record.response_headers['content-length'] || 0) > 1048576) {
        record.body_omitted = 'declared response size exceeds 1 MiB';
        return;
      }
      const body = await Promise.race([
        response.body(),
        new Promise((_, reject) => { timeout = setTimeout(() => reject(new Error('response body capture timed out')), 1500); }),
      ]);
      const limit = Math.min(131072, remainingBodyBytes);
      record.body_truncated = body.length > limit;
      const captured = body.subarray(0, limit);
      remainingBodyBytes -= captured.length;
      record.body = captured.toString('utf8');
      record.body_base64 = captured.toString('base64');
      record.body_encoding = 'utf-8';
    } catch (error) {
      record.capture_error = String(error).slice(0, 2000);
    } finally {
      clearTimeout(timeout);
    }
  };
  try {
    for (const identity of input.identities) {
      const result = { name: identity.name, status: 'not_run', steps: [], requests: [], blocked_requests: 0, dropped_requests: 0 };
      identities.push(result);
      if (expired) { result.error = 'run deadline exceeded'; continue; }
      let context;
      const pending = [];
      const records = new Map();
      const addRecord = record => {
        if (result.requests.length >= 500) { result.dropped_requests++; return false; }
        result.requests.push(record);
        return true;
      };
      try {
        context = await browser.newContext({
          baseURL: input.base_url,
          storageState: identity.storage_state || undefined,
          serviceWorkers: 'block',
          acceptDownloads: false,
        });
        active.add(context);
        if (expired) throw new Error('run deadline exceeded');
        context.setDefaultTimeout(input.timeout_ms);
        context.setDefaultNavigationTimeout(input.timeout_ms);
        await context.route('**/*', async route => {
          if (new URL(route.request().url()).origin !== origin) {
            result.blocked_requests++;
            await route.abort('blockedbyclient');
          } else {
            await route.continue();
          }
        });
        context.on('request', request => {
          if (new URL(request.url()).origin !== origin) return;
          const record = { source: 'browser', method: request.method(), url: request.url(), request_body: request.postData(), status: null };
          if (!addRecord(record)) return;
          records.set(request, record);
          pending.push(request.allHeaders().then(headers => { record.request_headers = headers; }).catch(error => { record.capture_error = String(error); }));
        });
        context.on('requestfailed', request => {
          const record = records.get(request);
          if (record) record.capture_error = request.failure()?.errorText || 'request failed';
        });
        context.on('response', response => {
          const record = records.get(response.request());
          if (!record) return;
          record.status = response.status();
          pending.push(readBody(response, record));
        });
        const current = await context.newPage();
        // Context routes only cover the first URL of a redirect chain. Inspect
        // every redirect response before Chromium follows its Location header.
        const cdp = await context.newCDPSession(current);
        cdp.on('Fetch.requestPaused', event => {
          const guard = (async () => {
            const location = event.responseHeaders?.find(header => header.name.toLowerCase() === 'location')?.value;
            const redirect = [301, 302, 303, 307, 308].includes(event.responseStatusCode);
            if (redirect && location && new URL(location, event.request.url).origin !== origin) {
              result.blocked_requests++;
              await cdp.send('Fetch.failRequest', { requestId: event.requestId, errorReason: 'BlockedByClient' });
            } else {
              await cdp.send('Fetch.continueRequest', { requestId: event.requestId });
            }
          })().catch(error => { if (!closing.has(context)) result.scope_error = String(error); });
          pending.push(guard);
        });
        await cdp.send('Fetch.enable', { patterns: [{ urlPattern: '*', requestStage: 'Response' }] });
        // Popup workflows need their own guarded page and are not supported yet.
        context.on('page', popup => { if (popup !== current) popup.close().catch(() => {}); });
        for (const [index, step] of identity.steps.entries()) {
          const progress = { index, action: step.action, status: 'running' };
          result.steps.push(progress);
          try {
            if (expired) throw new Error('run deadline exceeded');
            const locator = step.selector ? current.locator(step.selector) : null;
            switch (step.action) {
              case 'goto':
                await current.goto(step.url, { waitUntil: 'domcontentloaded' });
                break;
              case 'fill': await locator.fill(step.value || ''); break;
              case 'click': await locator.click(); break;
              case 'press': await locator.press(step.value); break;
              case 'select': await locator.selectOption(step.value); break;
              case 'check': await locator.check(); break;
              case 'expect_text':
                await locator.filter({ hasText: step.text }).waitFor({ state: 'visible' });
                break;
              case 'request': {
                const record = { source: 'api', method: step.method, url: step.url, request_body: step.body || null, status: null, request_headers_complete: false };
                // Playwright does not expose the API client's implicit wire
                // headers. Preserve known headers without calling them complete.
                record.request_headers = step.content_type ? { 'content-type': step.content_type } : {};
                const retained = addRecord(record);
                let response;
                try {
                  response = await context.request.fetch(step.url, {
                    method: step.method,
                    data: step.body || undefined,
                    headers: record.request_headers,
                    timeout: input.timeout_ms,
                    maxRedirects: 0,
                    failOnStatusCode: false,
                  });
                  record.status = response.status();
                  if (retained) await readBody(response, record);
                  progress.http_status = response.status();
                  if (step.expect_status && response.status() !== step.expect_status)
                    throw new Error(`HTTP status ${response.status()}, expected ${step.expect_status}`);
                } catch (error) {
                  if (record.status === null) record.capture_error = String(error).slice(0, 2000);
                  throw error;
                } finally { if (response) await response.dispose(); }
                break;
              }
              default: throw new Error(`Unsupported action: ${step.action}`);
            }
            progress.status = 'completed';
          } catch (error) {
            progress.status = 'failed';
            progress.error = String(error).slice(0, 4000);
            throw error;
          }
        }
        if (result.scope_error) throw new Error(result.scope_error);
        result.status = 'completed';
      } catch (error) {
        result.status = 'failed';
        result.error = String(error).slice(0, 4000);
      } finally {
        await Promise.allSettled(pending);
        if (context) {
          try { await closeContext(context); }
          catch (error) { result.cleanup_error = String(error); result.status = 'failed'; }
          active.delete(context);
        }
      }
      result.capture_complete = !result.dropped_requests && result.requests.every(record => record.status !== null && record.request_headers_complete !== false && !record.capture_error && !record.body_omitted && !record.body_truncated);
    }
    const completed = identities.filter(identity => identity.status === 'completed').length;
    return { status: completed === identities.length ? 'completed' : completed ? 'partial' : 'failed', timed_out: expired, origin, identities, finding_classification: 'not_performed' };
  } finally {
    clearTimeout(timer);
    for (const context of active) await closeContext(context).catch(() => {});
    await Promise.allSettled(closing.values());
  }
}
