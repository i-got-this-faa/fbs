const FOCUSABLE_SELECTOR = [
	'a[href]',
	'area[href]',
	'button:not([disabled])',
	'input:not([disabled]):not([type="hidden"])',
	'select:not([disabled])',
	'textarea:not([disabled])',
	'[tabindex]:not([tabindex="-1"])'
].join(',');

function getFocusableElements(container: HTMLElement): HTMLElement[] {
	return Array.from(container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter(
		(el) => el.tabIndex !== -1 && !el.hasAttribute('disabled') && !el.closest('[inert]')
	);
}

/**
 * Svelte action for modal dialogs: moves focus inside on mount, keeps Tab
 * cycling within the dialog, marks sibling background subtrees inert, and
 * restores focus to the previously focused element on destroy.
 */
export function trapFocus(node: HTMLElement) {
	const previousFocus =
		document.activeElement instanceof HTMLElement ? document.activeElement : null;

	// Mark siblings of the nearest dialog root inert so background controls cannot be reached.
	const dialogRoot = node.closest<HTMLElement>('[role="dialog"]') ?? node;
	const inerted: HTMLElement[] = [];
	if (dialogRoot.parentElement) {
		for (const sibling of Array.from(dialogRoot.parentElement.children)) {
			if (
				sibling instanceof HTMLElement &&
				sibling !== dialogRoot &&
				!sibling.hasAttribute('inert')
			) {
				sibling.setAttribute('inert', '');
				inerted.push(sibling);
			}
		}
	}

	const focusFirst = () => {
		const focusable = getFocusableElements(node);
		if (focusable.length > 0) {
			focusable[0].focus();
		} else {
			node.focus();
		}
	};

	const rafId = requestAnimationFrame(focusFirst);

	const handleKeydown = (event: KeyboardEvent) => {
		if (event.key !== 'Tab') return;
		const focusable = getFocusableElements(node);
		if (focusable.length === 0) {
			event.preventDefault();
			node.focus();
			return;
		}
		const first = focusable[0];
		const last = focusable[focusable.length - 1];
		const active = document.activeElement;

		if (event.shiftKey) {
			if (active === first || !node.contains(active)) {
				event.preventDefault();
				last.focus();
			}
		} else if (active === last || !node.contains(active)) {
			event.preventDefault();
			first.focus();
		}
	};

	node.addEventListener('keydown', handleKeydown);

	return {
		destroy() {
			cancelAnimationFrame(rafId);
			node.removeEventListener('keydown', handleKeydown);
			for (const el of inerted) {
				el.removeAttribute('inert');
			}
			if (previousFocus && previousFocus.isConnected) {
				previousFocus.focus();
			}
		}
	};
}
