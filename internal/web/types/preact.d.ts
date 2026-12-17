// Just enough of preact 10's types for the web UI's type check (tsconfig.json):
// the parts src uses. vendor/preact.module.js is the code.
declare module 'preact' {
  export type ComponentChildren = any;
  export interface VNode<P = any> { type: any; props: P; key: any }
  export function h(type: any, props?: any, ...children: any[]): VNode;
  export const Fragment: any;
  export function render(vnode: any, parent: Element | null): void;
  export abstract class Component<P = {}, S = {}> {
    constructor(props?: P);
    props: Readonly<P & { children?: ComponentChildren }>;
    state: Readonly<S>;
    setState(s: Partial<S> | ((prev: S, props: P) => Partial<S>)): void;
    forceUpdate(): void;
    shouldComponentUpdate?(next: P, nextState: S): boolean;
    componentDidCatch?(error: any, info: any): void;
    abstract render(props?: P, state?: S): any;
  }
  export namespace h {
    export namespace JSX {
      type Element = VNode<any>;
      interface ElementClass { render(): any }
      interface ElementAttributesProperty { props: {} }
      interface ElementChildrenAttribute { children: {} }
      interface IntrinsicAttributes { key?: any }
      interface IntrinsicElements { [name: string]: any }
    }
  }
}
