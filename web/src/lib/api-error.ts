export class ApiError extends Error {
  readonly status: number;

  constructor(message: string, status: number) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

// 只有明确的 404 才表示资源不存在；网络错误与 5xx 不能当作「已删除」处理。
export function isNotFoundError(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404;
}
