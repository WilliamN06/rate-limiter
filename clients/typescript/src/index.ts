// Main client
export { RateLimiter } from './client';

// Middleware
export { createMiddleware } from './middleware';

// Types
export type {
  RateLimiterConfig,
  CheckParams,
  CheckResult,
  MiddlewareOptions,
  ConfigResponse,
  ErrorResponse,
} from './types';

// Errors
export {
  RateLimiterError,
  ConnectionError,
  TimeoutError,
  ServerError,
  ValidationError,
} from './errors';

// Importing ./middleware above also adds limiter.middleware() to RateLimiter

// Default export
import { RateLimiter as DefaultRateLimiter } from './client';
export default DefaultRateLimiter;