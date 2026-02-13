/**
 * 侧边栏管理模块
 * 统一管理侧边栏菜单的显示、隐藏和激活状态
 */
const Sidebar = (function() {
    // 菜单配置
    const menus = [
        { id: 'dashboard', label: '仪表盘', icon: 'M3 12l2-2m0 0l7-7 7 7M5 10v10a1 1 0 001 1h3m10-11l2 2m-2-2v10a1 1 0 01-1 1h-3m-6 0a1 1 0 001-1v-4a1 1 0 011-1h2a1 1 0 011 1v4a1 1 0 001 1m-6 0h6', href: 'dashboard.html', roles: ['all'] },
        { id: 'sessions', label: '会话管理', icon: 'M9.75 17L9 20l-1 1h8l-1-1-.75-3M3 13h18M5 17h14a2 2 0 002-2V5a2 2 0 00-2-2H5a2 2 0 00-2 2v10a2 2 0 002 2z', href: 'sessions.html', roles: ['all'] },
        { id: 'devices', label: '设备管理', icon: 'M9 3v2m6-2v2M9 19v2m6-2v2M5 9H3m2 6H3m18-6h-2m2 6h-2M7 19h10a2 2 0 002-2V7a2 2 0 00-2-2H7a2 2 0 00-2 2v10a2 2 0 002 2zM9 9h6v6H9V9z', href: 'devices.html', roles: ['all'] },
        { id: 'alerts', label: '告警管理', icon: 'M12 8v4m0 4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z', href: 'alerts.html', roles: ['admin', 'operator'] },
        { id: 'system', label: '系统监控', icon: 'M9 19v-6a2 2 0 00-2-2H5a2 2 0 00-2 2v6a2 2 0 002 2h2a2 2 0 002-2zm0 0V9a2 2 0 012-2h2a2 2 0 012 2v10m-6 0a2 2 0 002 2h2a2 2 0 002-2m0 0V5a2 2 0 012-2h2a2 2 0 012 2v14a2 2 0 01-2 2h-2a2 2 0 01-2-2z', href: 'system.html', roles: ['all'] },
        { id: 'export', label: '数据导出', icon: 'M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4', href: 'export.html', roles: ['all'] },
        { id: 'users', label: '用户管理', icon: 'M12 4.354a4 4 0 110 5.292M15 21H3v-1a6 6 0 0112 0v1zm0 0h6v-1a6 6 0 00-9-5.197M13 7a4 4 0 11-8 0 4 4 0 018 0z', href: 'users.html', roles: ['admin'] },
        { id: 'audit', label: '审计日志', icon: 'M9 17v2H5a2 2 0 01-2-2V7a2 2 0 012-2h4v2H5v10h4zm6-10V5h4a2 2 0 012 2v10a2 2 0 01-2 2h-4v-2h4V7h-4zm-3 4h4m-4 4h4m-4-8h4', href: 'audit.html', roles: ['admin'] },
    ];

    // 角色显示名称映射
    const roleLabels = {
        admin: '管理员',
        operator: '操作员',
        viewer: '只读'
    };

    /**
     * 检查用户是否有权限访问菜单
     */
    function hasPermission(user, menu) {
        if (menu.roles.includes('all')) return true;
        return user && menu.roles.includes(user.role);
    }

    /**
     * 获取当前激活的菜单ID
     */
    function getCurrentPageId() {
        const path = window.location.pathname;
        const filename = path.substring(path.lastIndexOf('/') + 1);
        const menu = menus.find(m => m.href === filename);
        return menu ? menu.id : 'dashboard';
    }

    /**
     * 渲染侧边栏菜单
     */
    function render() {
        const user = Auth.getUser();
        if (!user) return;

        const currentId = getCurrentPageId();
        const navContainer = document.querySelector('aside nav');
        if (!navContainer) return;

        // 清空现有菜单
        navContainer.innerHTML = '';

        // 渲染菜单项
        menus.forEach(menu => {
            if (!hasPermission(user, menu)) return;

            const isActive = menu.id === currentId;
            const a = document.createElement('a');
            a.href = menu.href;
            a.className = `flex items-center space-x-3 px-4 py-3 rounded-xl transition ${
                isActive
                    ? 'bg-white/10 text-white'
                    : 'text-gray-400 hover:bg-white/5 hover:text-white'
            }`;

            a.innerHTML = `
                <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="${menu.icon}"></path>
                </svg>
                <span>${menu.label}</span>
            `;

            navContainer.appendChild(a);
        });

        // 更新用户信息
        updateUserInfo(user);

        // 添加修改密码按钮
        addChangePasswordButton();
    }

    /**
     * 更新用户信息显示
     */
    function updateUserInfo(user) {
        const userNameEl = document.getElementById('userName');
        const userAvatarEl = document.getElementById('userAvatar');
        const userRoleEl = document.getElementById('userRole');

        if (userNameEl) userNameEl.textContent = user.username;
        if (userAvatarEl) userAvatarEl.textContent = user.username.charAt(0).toUpperCase();
        if (userRoleEl) userRoleEl.textContent = roleLabels[user.role] || user.role;
    }

    /**
     * 添加修改密码按钮
     */
    function addChangePasswordButton() {
        const userSection = document.querySelector('aside .absolute.bottom-0 .flex.items-center.justify-between');
        if (!userSection) return;

        // 检查是否已添加
        if (document.getElementById('changePasswordBtn')) return;

        // 创建修改密码按钮
        const changePwdBtn = document.createElement('button');
        changePwdBtn.id = 'changePasswordBtn';
        changePwdBtn.className = 'p-2 text-gray-400 hover:text-white transition';
        changePwdBtn.title = '修改密码';
        changePwdBtn.innerHTML = `
            <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 7a2 2 0 012 2m4 0a6 6 0 01-7.743 5.743L11 17H9v2H7v2H4a1 1 0 01-1-1v-2.586a1 1 0 01.293-.707l5.964-5.964A6 6 0 1121 9z"></path>
            </svg>
        `;
        changePwdBtn.onclick = showChangePasswordModal;
        userSection.appendChild(changePwdBtn);
    }

    /**
     * 显示修改密码弹窗
     */
    function showChangePasswordModal() {
        // 创建弹窗
        const modal = document.createElement('div');
        modal.id = 'changePasswordModal';
        modal.className = 'fixed inset-0 bg-black/50 hidden items-center justify-center z-50';
        modal.innerHTML = `
            <div class="bg-white rounded-2xl p-6 w-full max-w-md mx-4">
                <h3 class="text-lg font-semibold text-gray-800 mb-4">修改密码</h3>
                <form id="changePasswordForm" class="space-y-4">
                    <div>
                        <label class="block text-sm font-medium text-gray-700 mb-1">当前密码</label>
                        <input type="password" name="oldPassword" required
                               class="w-full px-4 py-2 border border-gray-200 rounded-xl focus:ring-2 focus:ring-blue-500 focus:border-transparent">
                    </div>
                    <div>
                        <label class="block text-sm font-medium text-gray-700 mb-1">新密码</label>
                        <input type="password" name="newPassword" required minlength="6"
                               class="w-full px-4 py-2 border border-gray-200 rounded-xl focus:ring-2 focus:ring-blue-500 focus:border-transparent">
                    </div>
                    <div>
                        <label class="block text-sm font-medium text-gray-700 mb-1">确认新密码</label>
                        <input type="password" name="confirmPassword" required minlength="6"
                               class="w-full px-4 py-2 border border-gray-200 rounded-xl focus:ring-2 focus:ring-blue-500 focus:border-transparent">
                    </div>
                    <div id="changePasswordError" class="hidden text-sm text-red-500"></div>
                    <div id="changePasswordSuccess" class="hidden text-sm text-green-500"></div>
                    <div class="flex justify-end space-x-3 pt-4">
                        <button type="button" onclick="Sidebar.closeChangePasswordModal()"
                                class="px-4 py-2 text-gray-600 hover:bg-gray-100 rounded-lg transition">取消</button>
                        <button type="submit" class="px-4 py-2 bg-blue-500 text-white rounded-lg hover:bg-blue-600 transition">确认修改</button>
                    </div>
                </form>
            </div>
        `;

        document.body.appendChild(modal);

        // 显示弹窗
        modal.classList.remove('hidden');
        modal.classList.add('flex');

        // 绑定表单提交
        const form = document.getElementById('changePasswordForm');
        form.addEventListener('submit', handleChangePasswordSubmit);
    }

    /**
     * 关闭修改密码弹窗
     */
    function closeChangePasswordModal() {
        const modal = document.getElementById('changePasswordModal');
        if (modal) {
            modal.classList.add('hidden');
            modal.classList.remove('flex');
            setTimeout(() => modal.remove(), 300);
        }
    }

    /**
     * 处理修改密码表单提交
     */
    async function handleChangePasswordSubmit(e) {
        e.preventDefault();

        const form = e.target;
        const oldPassword = form.oldPassword.value;
        const newPassword = form.newPassword.value;
        const confirmPassword = form.confirmPassword.value;
        const errorEl = document.getElementById('changePasswordError');
        const successEl = document.getElementById('changePasswordSuccess');

        // 隐藏之前的消息
        errorEl.classList.add('hidden');
        successEl.classList.add('hidden');

        // 验证新密码
        if (newPassword !== confirmPassword) {
            errorEl.textContent = '两次输入的新密码不一致';
            errorEl.classList.remove('hidden');
            return;
        }

        if (newPassword.length < 6) {
            errorEl.textContent = '新密码长度至少为6位';
            errorEl.classList.remove('hidden');
            return;
        }

        if (oldPassword === newPassword) {
            errorEl.textContent = '新密码不能与当前密码相同';
            errorEl.classList.remove('hidden');
            return;
        }

        try {
            await Auth.changePassword(oldPassword, newPassword);
            successEl.textContent = '密码修改成功！';
            successEl.classList.remove('hidden');

            // 清空表单
            form.reset();

            // 2秒后关闭弹窗
            setTimeout(() => {
                closeChangePasswordModal();
            }, 2000);
        } catch (err) {
            errorEl.textContent = err.message || '修改密码失败';
            errorEl.classList.remove('hidden');
        }
    }

    /**
     * 初始化侧边栏
     * @param {string} currentPageId - 当前页面ID（可选，自动检测）
     */
    function init(currentPageId) {
        if (!Auth.requireAuth()) return;

        render();
    }

    // 公开API
    return {
        init,
        render,
        getCurrentPageId,
        menus,
        closeChangePasswordModal
    };
})();
