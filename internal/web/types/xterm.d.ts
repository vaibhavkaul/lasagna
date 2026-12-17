// Just enough of @xterm/xterm's types for the web UI's type check: the
// Terminal calls src makes. vendor/xterm.js is the code.
declare module '@xterm/xterm' {
  export class Terminal {
    constructor(options?: Record<string, any>);
    options: Record<string, any>;
    open(parent: HTMLElement): void;
    onData(f: (data: string) => void): { dispose(): void };
    attachCustomWheelEventHandler(f: (e: WheelEvent) => boolean): void;
    attachCustomKeyEventHandler(f: (e: KeyboardEvent) => boolean): void;
    resize(cols: number, rows: number): void;
    write(data: string): void;
    dispose(): void;
  }
}
