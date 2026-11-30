import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { modalDialog } from '../src/lib/utils/focus-trap';

type Listener = (event: unknown) => void;

class FakeNode {
	parentElement: FakeElement | null = null;
	children: FakeElement[] = [];
	isConnected = true;

	contains(target: unknown): boolean {
		if (target === this) return true;
		for (const child of this.children) {
			if (child.contains(target)) return true;
		}
		return false;
	}
}

class FakeElement extends FakeNode {
	readonly tagName: string;
	tabIndex = 0;
	private attrs = new Map<string, string>();
	private listeners = new Map<string, Set<Listener>>();
	private doc: FakeDocument;

	constructor(doc: FakeDocument, tagName: string) {
		super();
		this.doc = doc;
		this.tagName = tagName.toUpperCase();
	}

	appendChild(child: FakeElement): FakeElement {
		child.parentElement = this;
		this.children.push(child);
		return child;
	}

	setAttribute(name: string, value: string): void {
		this.attrs.set(name, value);
	}

	removeAttribute(name: string): void {
		this.attrs.delete(name);
	}

	hasAttribute(name: string): boolean {
		return this.attrs.has(name);
	}

	closest(selector: string): FakeElement | null {
		const attrMatch = /^\[([a-zA-Z0-9_-]+)\]$/.exec(selector);
		if (!attrMatch) return null;
		const attr = attrMatch[1];
		if (this.hasAttribute(attr)) return this;
		let cur = this.parentElement;
		while (cur) {
			if (cur.hasAttribute(attr)) return cur;
			cur = cur.parentElement;
		}
		return null;
	}

	querySelectorAll(): FakeElement[] {
		const found: FakeElement[] = [];
		const visit = (node: FakeElement) => {
			for (const child of node.children) {
				if (
					(child.tagName === 'BUTTON' || child.tagName === 'INPUT') &&
					!child.hasAttribute('disabled')
				) {
					found.push(child);
				}
				visit(child);
			}
		};
		visit(this);
		return found;
	}

	focus(): void {
		this.doc.activeElement = this;
	}

	addEventListener(type: string, listener: Listener): void {
		let set = this.listeners.get(type);
		if (!set) {
			set = new Set();
			this.listeners.set(type, set);
		}
		set.add(listener);
	}

	removeEventListener(type: string, listener: Listener): void {
		this.listeners.get(type)?.delete(listener);
	}

	dispatch(type: string, event: Record<string, unknown>): void {
		for (const listener of this.listeners.get(type) ?? []) {
			listener(event);
		}
	}
}

class FakeDialogElement extends FakeElement {
	open = false;
	showModalCalls = 0;
	closeCalls = 0;
	showModal?: () => void;
	close?: () => void;

	constructor(doc: FakeDocument, supportsShowModal = true) {
		super(doc, 'dialog');
		this.tabIndex = -1;
		if (supportsShowModal) {
			this.showModal = () => {
				this.open = true;
				this.showModalCalls += 1;
			};
			this.close = () => {
				this.open = false;
				this.closeCalls += 1;
			};
		}
	}
}

class FakeDocument {
	readonly body: FakeElement;
	activeElement: FakeElement | null = null;
	private listeners = new Map<string, Set<Listener>>();

	constructor() {
		this.body = new FakeElement(this, 'body');
	}

	addEventListener(type: string, listener: Listener): void {
		let set = this.listeners.get(type);
		if (!set) {
			set = new Set();
			this.listeners.set(type, set);
		}
		set.add(listener);
	}

	removeEventListener(type: string, listener: Listener): void {
		this.listeners.get(type)?.delete(listener);
	}

	dispatch(type: string, event: Record<string, unknown>): void {
		for (const listener of this.listeners.get(type) ?? []) {
			listener(event);
		}
	}
}

function makeEvent(overrides: Record<string, unknown> = {}) {
	let prevented = false;
	return {
		...overrides,
		get defaultPrevented() {
			return prevented;
		},
		preventDefault() {
			prevented = true;
		}
	};
}

describe('modalDialog focus containment', () => {
	const originalGlobals = {
		document: globalThis.document,
		HTMLElement: globalThis.HTMLElement,
		Node: globalThis.Node,
		getComputedStyle: globalThis.getComputedStyle
	};

	let fakeDoc: FakeDocument;

	beforeEach(() => {
		fakeDoc = new FakeDocument();
		Object.defineProperty(globalThis, 'document', { value: fakeDoc, configurable: true });
		Object.defineProperty(globalThis, 'HTMLElement', { value: FakeElement, configurable: true });
		Object.defineProperty(globalThis, 'Node', { value: FakeNode, configurable: true });
		Object.defineProperty(globalThis, 'getComputedStyle', {
			value: () => ({ display: 'block', visibility: 'visible' }),
			configurable: true
		});
	});

	afterEach(() => {
		Object.defineProperty(globalThis, 'document', {
			value: originalGlobals.document,
			configurable: true
		});
		Object.defineProperty(globalThis, 'HTMLElement', {
			value: originalGlobals.HTMLElement,
			configurable: true
		});
		Object.defineProperty(globalThis, 'Node', {
			value: originalGlobals.Node,
			configurable: true
		});
		Object.defineProperty(globalThis, 'getComputedStyle', {
			value: originalGlobals.getComputedStyle,
			configurable: true
		});
	});

	test('calls showModal, moves focus inside, loops Tab/Shift+Tab, and restores focus', () => {
		const trigger = new FakeElement(fakeDoc, 'button');
		fakeDoc.body.appendChild(trigger);
		trigger.focus();

		const dialog = new FakeDialogElement(fakeDoc, true);
		const first = new FakeElement(fakeDoc, 'input');
		const second = new FakeElement(fakeDoc, 'button');
		dialog.appendChild(first);
		dialog.appendChild(second);
		fakeDoc.body.appendChild(dialog);

		const action = modalDialog(dialog as unknown as HTMLDialogElement, { onclose: () => {} });

		expect(dialog.showModalCalls).toBe(1);
		expect(dialog.open).toBe(true);
		expect(fakeDoc.activeElement).toBe(first);

		// Shift+Tab on first wraps to last
		const shiftTab = makeEvent({ key: 'Tab', shiftKey: true });
		fakeDoc.dispatch('keydown', shiftTab);
		expect(shiftTab.defaultPrevented).toBe(true);
		expect(fakeDoc.activeElement).toBe(second);

		// Tab on last wraps to first
		const forwardTab = makeEvent({ key: 'Tab', shiftKey: false });
		fakeDoc.dispatch('keydown', forwardTab);
		expect(forwardTab.defaultPrevented).toBe(true);
		expect(fakeDoc.activeElement).toBe(first);

		// Focus escaping outside dialog is pulled back in
		fakeDoc.dispatch('focusin', { target: trigger });
		expect(fakeDoc.activeElement).toBe(first);

		action.destroy();
		expect(dialog.closeCalls).toBe(1);
		expect(dialog.open).toBe(false);
		expect(fakeDoc.activeElement).toBe(trigger);
	});

	test('holds focus on dialog when all buttons are disabled and blocks dismiss when loading', () => {
		const dialog = new FakeDialogElement(fakeDoc, true);
		const cancelBtn = new FakeElement(fakeDoc, 'button');
		const confirmBtn = new FakeElement(fakeDoc, 'button');
		cancelBtn.setAttribute('disabled', '');
		confirmBtn.setAttribute('disabled', '');
		dialog.appendChild(cancelBtn);
		dialog.appendChild(confirmBtn);
		fakeDoc.body.appendChild(dialog);

		let closeCount = 0;
		const action = modalDialog(dialog as unknown as HTMLDialogElement, {
			onclose: () => {
				closeCount += 1;
			},
			dismissible: false
		});

		expect(fakeDoc.activeElement).toBe(dialog);

		const tabEvent = makeEvent({ key: 'Tab', shiftKey: false });
		fakeDoc.dispatch('keydown', tabEvent);
		expect(tabEvent.defaultPrevented).toBe(true);
		expect(fakeDoc.activeElement).toBe(dialog);

		// Escape, cancel, and backdrop click are blocked while dismissible=false
		const escEvent = makeEvent({ key: 'Escape' });
		fakeDoc.dispatch('keydown', escEvent);
		expect(escEvent.defaultPrevented).toBe(true);
		expect(closeCount).toBe(0);

		const cancelEvent = makeEvent({});
		dialog.dispatch('cancel', cancelEvent);
		expect(cancelEvent.defaultPrevented).toBe(true);
		expect(closeCount).toBe(0);

		dialog.dispatch('pointerdown', { target: dialog });
		dialog.dispatch('click', { target: dialog });
		expect(closeCount).toBe(0);

		// Re-enabling dismissible allows Escape and backdrop clicks, but not inner-to-backdrop drags
		action.update({
			onclose: () => {
				closeCount += 1;
			},
			dismissible: true
		});

		dialog.dispatch('pointerdown', { target: cancelBtn });
		dialog.dispatch('click', { target: dialog });
		expect(closeCount).toBe(0);

		dialog.dispatch('pointerdown', { target: dialog });
		dialog.dispatch('click', { target: dialog });
		expect(closeCount).toBe(1);

		const escAllowed = makeEvent({ key: 'Escape' });
		fakeDoc.dispatch('keydown', escAllowed);
		expect(closeCount).toBe(2);

		action.destroy();
	});

	test('fallback marks ancestor siblings up to document.body inert and restores them', () => {
		// Mirror app/+layout.svelte hierarchy: body -> shell -> (sidebar, column -> (topbar, main -> (content, dialog)))
		const shell = new FakeElement(fakeDoc, 'div');
		const sidebar = new FakeElement(fakeDoc, 'aside');
		const column = new FakeElement(fakeDoc, 'div');
		const topbar = new FakeElement(fakeDoc, 'header');
		const main = new FakeElement(fakeDoc, 'main');
		const pageContent = new FakeElement(fakeDoc, 'section');
		const preInert = new FakeElement(fakeDoc, 'div');
		preInert.setAttribute('inert', '');

		const dialog = new FakeDialogElement(fakeDoc, false);
		const btn = new FakeElement(fakeDoc, 'button');
		dialog.appendChild(btn);

		main.appendChild(pageContent);
		main.appendChild(preInert);
		main.appendChild(dialog);
		column.appendChild(topbar);
		column.appendChild(main);
		shell.appendChild(sidebar);
		shell.appendChild(column);
		fakeDoc.body.appendChild(shell);

		const action = modalDialog(dialog as unknown as HTMLDialogElement, { onclose: () => {} });

		expect(sidebar.hasAttribute('inert')).toBe(true);
		expect(topbar.hasAttribute('inert')).toBe(true);
		expect(pageContent.hasAttribute('inert')).toBe(true);
		expect(preInert.hasAttribute('inert')).toBe(true);
		expect(dialog.hasAttribute('inert')).toBe(false);

		action.destroy();

		expect(sidebar.hasAttribute('inert')).toBe(false);
		expect(topbar.hasAttribute('inert')).toBe(false);
		expect(pageContent.hasAttribute('inert')).toBe(false);
		expect(preInert.hasAttribute('inert')).toBe(true);
	});
});
