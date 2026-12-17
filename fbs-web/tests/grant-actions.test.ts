import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { MockFbsClient } from '../src/lib/services/mock-client';
import { GRANT_ACTIONS } from '../src/lib/types/api';

const repoRoot = join(import.meta.dir, '..', '..');

/** Reads the server's grantable action strings from fbs-core's IAM package. */
function serverGrantableActions(): string[] {
	const source = readFileSync(join(repoRoot, 'fbs-core/internal/iam/iam.go'), 'utf8');
	const values = new Map(
		[...source.matchAll(/^\s*(Action\w+)\s+Action\s*=\s*"([^"]+)"/gm)].map((m) => [m[1], m[2]])
	);
	const block = source.match(/var grantableActions = \[\]Action\{([^}]*)\}/)?.[1];
	if (!block) throw new Error('grantableActions not found in iam.go');
	return block
		.split(',')
		.map((name) => name.trim())
		.filter(Boolean)
		.map((name) => {
			const value = values.get(name);
			if (!value) throw new Error(`unknown action constant ${name}`);
			return value;
		});
}

describe('grant actions', () => {
	test('the console offers exactly the actions the server can grant', () => {
		const consoleActions: string[] = [...GRANT_ACTIONS];
		expect(consoleActions.sort()).toEqual(serverGrantableActions().sort());
		const form = readFileSync(
			join(import.meta.dir, '../src/lib/components/BucketGrants.svelte'),
			'utf8'
		);
		for (const action of GRANT_ACTIONS) {
			expect(form).toContain(`value: '${action}'`);
		}
	});

	test('restore access can be granted', async () => {
		const client = new MockFbsClient();
		const grants = await client.createBucketGrants('media-assets', {
			granteeUserId: 'usr_002',
			actions: ['s3:RestoreObject'],
			keyPrefix: 'archive/'
		});
		expect(grants.map((grant) => grant.action)).toEqual(['s3:RestoreObject']);
	});
});
