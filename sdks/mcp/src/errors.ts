export class MiddleMonitorError extends Error {
  constructor(message: string) {
    super(message);
    this.name = new.target.name;
  }
}

export class ConfigMissingError extends MiddleMonitorError {
  constructor(variable: string) {
    super(`missing required environment variable ${variable}`);
  }
}

export class BaseUrlInvalidError extends MiddleMonitorError {
  constructor(value: string) {
    super(`MM_BASE_URL is not a valid url: ${value}`);
  }
}

// Guards the read-only contract: an org api key carries write access, so the
// server refuses any path it did not declare itself.
export class WriteNotAllowedError extends MiddleMonitorError {
  constructor(method: string, path: string) {
    super(`refusing ${method} ${path}: this server only reads`);
  }
}

export class ApiError extends MiddleMonitorError {
  constructor(
    readonly method: string,
    readonly path: string,
    readonly status: number,
    readonly body: string,
  ) {
    super(`api ${method} ${path}: ${status} ${body.slice(0, 200)}`);
  }
}

export class TimeRangeInvalidError extends MiddleMonitorError {
  constructor(value: string) {
    super(`not a timestamp or a relative offset like -2h: ${value}`);
  }
}
