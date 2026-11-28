// The adapter uses only the documented miniprogram-automator API. It never owns the project window.
const fs = require('node:fs');
const input = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
const emit = (kind, value = {}) => process.stdout.write(`${JSON.stringify({ kind, ...value })}\n`);
const artifact = (name, value) => {
  const data = Buffer.isBuffer(value) ? value : Buffer.from(JSON.stringify(value));
  if (data.length > 2 * 1024 * 1024) throw new Error('单项小程序证据超过 2 MiB，未视为完整');
  emit('artifact', { name, base64: data.toString('base64') });
};
let miniProgram;
const disconnect = () => {
  const connected = miniProgram;
  miniProgram = undefined;
  if (connected) connected.disconnect();
};
const timer = setTimeout(() => {
  emit('error', { error: '小程序运行时超时' });
  try { disconnect(); } finally { process.exit(1); }
}, input.timeout_seconds * 1000);

(async () => {
  let automator;
  try { automator = require(process.argv[1]); }
  catch (error) { emit('unavailable', { error: `无法读取已有 miniprogram-automator: ${error.message}` }); return; }
  miniProgram = await automator.connect({ wsEndpoint: input.ws_endpoint });
  miniProgram.on('console', value => emit('console', { value }));
  miniProgram.on('exception', value => emit('exception', { value }));
  const account = await miniProgram.callWxMethod('getAccountInfoSync');
  if (account?.miniProgram?.appId !== input.app_id) throw new Error('运行中的小程序 appId 与声明不符，拒绝操作');
  const system = await miniProgram.systemInfo();
  emit('environment', { value: { app: account.miniProgram, system, endpoint: input.ws_endpoint } });
  let page = await miniProgram.currentPage();
  for (const [index, step] of input.steps.entries()) {
    const name = `step-${String(index + 1).padStart(2, '0')}`;
    const result = { index: index + 1, action: step.action, state: 'observed' };
    try {
      switch (step.action) {
        case 'navigate': page = await miniProgram.navigateTo(step.path); break;
        case 'tap':
        case 'input':
        case 'wxml': {
          page = await miniProgram.currentPage();
          const element = page && await page.$(step.selector);
          if (!element) throw new Error(`未找到元素: ${step.selector}`);
          if (step.action === 'tap') await element.tap();
          if (step.action === 'input') await element.input(step.text);
          if (step.action === 'wxml') artifact(`${name}.json`, { wxml: await element.outerWxml(), page: page.path });
          break;
        }
        case 'screenshot': {
          if (system.platform !== 'devtools') throw new Error('SDK 截图仅支持开发者工具模拟器，当前运行环境不可用');
          const encoded = await miniProgram.screenshot();
          if (typeof encoded !== 'string') throw new Error('SDK 未返回截图');
          artifact(`${name}.png`, Buffer.from(encoded, 'base64'));
          break;
        }
        case 'request': {
          const options = { url: step.url, method: step.method || 'GET' };
          if (step.headers) options.header = step.headers;
          if (step.data !== undefined) options.data = step.data;
          const response = await miniProgram.callWxMethod('request', options);
          artifact(`${name}.json`, { request: options, response, source: 'explicit-native-wx-request', ambient_capture: false });
          result.status_code = response.statusCode;
          if (step.expected_status && response.statusCode !== step.expected_status) throw new Error(`请求状态 ${response.statusCode} 与预期 ${step.expected_status} 不符`);
          break;
        }
        default: throw new Error('不支持的小程序操作');
      }
      result.page = page?.path;
      emit('step', { value: result });
    } catch (error) {
      result.state = 'failed';
      result.error = error.message;
      emit('step', { value: result });
      throw error;
    }
  }
  emit('done');
})().catch(error => {
  emit('error', { error: error.stack || error.message });
  process.exitCode = 1;
}).finally(() => {
  try { disconnect(); }
  catch (error) { emit('error', { error: `断开 SDK 连接失败: ${error.message}` }); process.exitCode = 1; }
  clearTimeout(timer);
});
