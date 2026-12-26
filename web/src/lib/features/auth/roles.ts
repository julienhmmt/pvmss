export type AdminRole = 'admin' | 'operator' | 'auditor';

// This only controls navigation. The API authorizes every request.
export function canVisit(role: AdminRole | undefined, href: string): boolean {
	if (role !== 'operator' && role !== 'auditor') return true;
	const path = href.split(/[?#]/, 1)[0]?.replace(/\/$/, '') ?? '';
	if (['/dashboard', '/activity', '/vms', '/vms/create'].includes(path)) return false;
	if (path.startsWith('/vms/') && path.endsWith('/console')) return role === 'operator';
	if (role === 'auditor' && path === '/admin/cloud-images/new') return false;
	if (role === 'operator' && (path === '/admin' || path.startsWith('/admin/'))) {
		return ['/admin/login', '/admin/vms', '/admin/quota-requests', '/admin/templates'].includes(path) || path.startsWith('/admin/vms/');
	}
	return true;
}
