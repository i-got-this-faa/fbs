export interface ModalDialogOptions {
	onclose: () => void;
	dismissible?: boolean;
}

const FOCUSABLE_SELECTOR = [
	'a[href]',
	'area[href]',
	'button:not([disabled])',
	'input:not([disabled]):not([type="hidden"])',
	'select:not([disabled])',
	'textarea:not([disabled])',
	'[tabindex]:not([tabindex="-1"])'
].join(',');

const activeDialogs: HTMLDialogElement[] = [];
const inertRefCounts = new WeakMap<HTMLElement, number>();

function isElementVisible(el: HTMLElement): boolean {
	if (el.hasAttribute('hidden') || el.closest('[hidden]') || el.closest('[inert]')) {
		return false;
	}
	if (typeof getComputedStyle === 'function') {
		const style = getComputedStyle(el);
		if (style.display === 'none' || style.visibility === 'hidden') {
			return false;
		}
	}
	return true;
}

export function getFocusableElements(container: HTMLElement): HTMLElement[] {
	return Array.from(container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter(
		(el) => el.tabIndex !== -1 && !el.hasAttribute('disabled') && isElementVisible(el)
	);
}

function focusInitialElement(container: HTMLElement): void {
	const focusable = getFocusableElements(container);
	const active = document.activeElement;
	if (
		active instanceof HTMLElement &&
		active !== container &&
		container.contains(active) &&
		focusable.includes(active)
	) {
		return;
	}

	const autofocusTarget = focusable.find((el) => el.hasAttribute('autofocus'));
	if (autofocusTarget) {
		autofocusTarget.focus();
	} else if (focusable.length > 0) {
		focusable[0].focus();
	} else {
		container.focus();
	}
}

function inertBackgroundAncestors(dialog: HTMLElement): HTMLElement[] {
	const inerted: HTMLElement[] = [];
	let current: HTMLElement | null = dialog;

	while (current && current !== document.body && current.parentElement) {
		for (const sibling of Array.from(current.parentElement.children)) {
			if (!(sibling instanceof HTMLElement) || sibling === current) continue;
			const count = inertRefCounts.get(sibling) ?? 0;
			if (count === 0 && sibling.hasAttribute('inert')) {
				// Respect pre-existing inert state owned elsewhere.
				continue;
			}
			if (count === 0) {
				sibling.setAttribute('inert', '');
			}
			inertRefCounts.set(sibling, count + 1);
			inerted.push(sibling);
		}
		current = current.parentElement;
	}

	return inerted;
}

function restoreInertAncestors(elements: HTMLElement[]): void {
	for (const el of elements) {
		const count = inertRefCounts.get(el) ?? 0;
		if (count <= 1) {
			inertRefCounts.delete(el);
			el.removeAttribute('inert');
		} else {
			inertRefCounts.set(el, count - 1);
		}
	}
}

/**
 * Svelte action for native `<dialog>` modals: opens in the top layer via
 * `showModal()` (with ancestor-wide `inert` fallback), enters focus
 * immediately, traps Tab/Shift+Tab and `focusin` inside the dialog, handles
 * Escape/`cancel` and backdrop clicks while respecting `dismissible`, and
 * restores focus to the trigger element on destroy.
 */
export function modalDialog(dialog: HTMLDialogElement, options: ModalDialogOptions) {
	let currentOptions = options;
	const previousFocus =
		document.activeElement instanceof HTMLElement ? document.activeElement : null;

	let fallbackInerted: HTMLElement[] = [];
	if (typeof dialog.showModal === 'function') {
		if (!dialog.open) {
			dialog.showModal();
		}
	} else {
		fallbackInerted = inertBackgroundAncestors(dialog);
	}

	activeDialogs.push(dialog);
	focusInitialElement(dialog);

	const isTopmost = () => activeDialogs[activeDialogs.length - 1] === dialog;

	const handleKeydown = (event: KeyboardEvent) => {
		if (!isTopmost()) return;

		if (event.key === 'Escape') {
			event.preventDefault();
			if (currentOptions.dismissible !== false) {
				currentOptions.onclose();
			}
			return;
		}

		if (event.key !== 'Tab') return;

		const focusable = getFocusableElements(dialog);
		if (focusable.length === 0) {
			event.preventDefault();
			dialog.focus();
			return;
		}

		const first = focusable[0];
		const last = focusable[focusable.length - 1];
		const active = document.activeElement;

		if (event.shiftKey) {
			if (active === first || !(active instanceof Node) || !dialog.contains(active)) {
				event.preventDefault();
				last.focus();
			}
		} else if (active === last || !(active instanceof Node) || !dialog.contains(active)) {
			event.preventDefault();
			first.focus();
		}
	};

	const handleFocusIn = (event: FocusEvent) => {
		if (!isTopmost()) return;
		const target = event.target;
		if (target instanceof Node && !dialog.contains(target)) {
			focusInitialElement(dialog);
		}
	};

	const handleCancel = (event: Event) => {
		event.preventDefault();
		if (isTopmost() && currentOptions.dismissible !== false) {
			currentOptions.onclose();
		}
	};

	let pointerDownOnBackdrop = false;

	const handlePointerDown = (event: PointerEvent) => {
		pointerDownOnBackdrop = event.target === dialog;
	};

	const handlePointerCancel = () => {
		pointerDownOnBackdrop = false;
	};

	const handleClick = (event: MouseEvent) => {
		const shouldDismiss =
			pointerDownOnBackdrop &&
			event.target === dialog &&
			isTopmost() &&
			currentOptions.dismissible !== false;
		pointerDownOnBackdrop = false;
		if (shouldDismiss) {
			currentOptions.onclose();
		}
	};

	document.addEventListener('keydown', handleKeydown);
	document.addEventListener('focusin', handleFocusIn);
	dialog.addEventListener('cancel', handleCancel);
	dialog.addEventListener('pointerdown', handlePointerDown);
	dialog.addEventListener('pointercancel', handlePointerCancel);
	dialog.addEventListener('click', handleClick);

	return {
		update(nextOptions: ModalDialogOptions) {
			currentOptions = nextOptions;
		},
		destroy() {
			document.removeEventListener('keydown', handleKeydown);
			document.removeEventListener('focusin', handleFocusIn);
			dialog.removeEventListener('cancel', handleCancel);
			dialog.removeEventListener('pointerdown', handlePointerDown);
			dialog.removeEventListener('pointercancel', handlePointerCancel);
			dialog.removeEventListener('click', handleClick);

			const idx = activeDialogs.lastIndexOf(dialog);
			if (idx !== -1) {
				activeDialogs.splice(idx, 1);
			}

			if (dialog.open && typeof dialog.close === 'function') {
				dialog.close();
			}
			restoreInertAncestors(fallbackInerted);

			const nextTop = activeDialogs[activeDialogs.length - 1];
			if (nextTop) {
				focusInitialElement(nextTop);
			} else if (previousFocus && previousFocus.isConnected) {
				previousFocus.focus();
			}
		}
	};
}
