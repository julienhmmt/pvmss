// vitest mock for $app/state - page with a minimal stub.
export const page = {
	url: new URL('http://localhost/'),
	params: {},
	route: { id: '/' },
	status: 200,
	error: null,
	state: {},
	shallow: null
};

// No navigation ever runs in unit tests.
export const navigating = { from: null, to: null, type: null, complete: null };
