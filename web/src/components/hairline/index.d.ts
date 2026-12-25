type Drawing = (el: HTMLElement, options: { label: string; intensity: number; onRead: (text: string) => void }) => { destroy(): void };

export declare const andon: Drawing;
export declare const balance: Drawing;
export declare const line: Drawing;
export declare const rack: Drawing;
