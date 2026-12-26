// Just enough of preact/hooks' types for the web UI's type check: the hooks
// src uses. vendor/hooks.module.js is the code.
declare module 'preact/hooks' {
  type Update<S> = S | ((prev: S) => S);
  export function useState<S>(initial: S | (() => S)): [S, (v: Update<S>) => void];
  export const useLayoutEffect: typeof useEffect;
  export function useEffect(effect: () => void | (() => void), deps?: readonly unknown[]): void;
  export function useRef<T>(initial: T): { current: T };
  export function useRef<T>(initial: T | null): { current: T | null };
  export function useMemo<T>(make: () => T, deps: readonly unknown[]): T;
  export function useCallback<T extends (...args: any[]) => any>(f: T, deps: readonly unknown[]): T;
}
