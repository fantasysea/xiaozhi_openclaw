// Auth 认证模块
const Auth = {
    TOKEN_KEY: 'admin_token',
    USER_KEY: 'admin_user',

    // 登录
    async login(username, password) {
        const response = await fetch('/admin/auth/login', {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json',
            },
            body: JSON.stringify({ username, password }),
        });

        if (!response.ok) {
            const error = await response.json();
            throw new Error(error.error || '登录失败');
        }

        const data = await response.json();
        this.setToken(data.token);
        this.setUser(data.user);
        return data;
    },

    // 登出
    async logout() {
        try {
            await fetch('/admin/auth/logout', {
                method: 'POST',
                headers: this.getAuthHeaders(),
            });
        } catch (e) {
            console.error('Logout error:', e);
        } finally {
            this.clearAuth();
            window.location.href = 'login.html';
        }
    },

    // 获取当前用户信息
    async me() {
        const response = await fetch('/admin/auth/me', {
            headers: this.getAuthHeaders(),
        });

        if (!response.ok) {
            throw new Error('Failed to get user info');
        }

        return response.json();
    },

    // 修改密码
    async changePassword(oldPassword, newPassword) {
        const response = await fetch('/admin/auth/password', {
            method: 'PUT',
            headers: {
                ...this.getAuthHeaders(),
                'Content-Type': 'application/json',
            },
            body: JSON.stringify({ old_password: oldPassword, new_password: newPassword }),
        });

        if (!response.ok) {
            const error = await response.json();
            throw new Error(error.error || '修改密码失败');
        }

        return response.json();
    },

    // Token 管理
    setToken(token) {
        localStorage.setItem(this.TOKEN_KEY, token);
    },

    getToken() {
        return localStorage.getItem(this.TOKEN_KEY);
    },

    setUser(user) {
        localStorage.setItem(this.USER_KEY, JSON.stringify(user));
    },

    getUser() {
        const user = localStorage.getItem(this.USER_KEY);
        return user ? JSON.parse(user) : null;
    },

    clearAuth() {
        localStorage.removeItem(this.TOKEN_KEY);
        localStorage.removeItem(this.USER_KEY);
    },

    isLoggedIn() {
        return !!this.getToken();
    },

    getAuthHeaders() {
        const token = this.getToken();
        return token ? { 'Authorization': `Bearer ${token}` } : {};
    },

    // 检查权限
    isAdmin() {
        const user = this.getUser();
        return user && user.role === 'admin';
    },

    isOperator() {
        const user = this.getUser();
        return user && (user.role === 'admin' || user.role === 'operator');
    },

    // 保护页面
    requireAuth() {
        if (!this.isLoggedIn()) {
            window.location.href = 'login.html';
            return false;
        }
        return true;
    },
};

// API 请求封装
const API = {
    async request(url, options = {}) {
        const headers = {
            ...Auth.getAuthHeaders(),
            ...options.headers,
        };

        if (options.body && typeof options.body === 'object') {
            headers['Content-Type'] = 'application/json';
            options.body = JSON.stringify(options.body);
        }

        const response = await fetch(url, { ...options, headers });

        if (response.status === 401) {
            Auth.clearAuth();
            window.location.href = 'login.html';
            throw new Error('Unauthorized');
        }

        if (!response.ok) {
            const error = await response.json().catch(() => ({}));
            throw new Error(error.error || `HTTP ${response.status}`);
        }

        return response.json();
    },

    get(url) {
        return this.request(url);
    },

    post(url, body) {
        return this.request(url, { method: 'POST', body });
    },

    put(url, body) {
        return this.request(url, { method: 'PUT', body });
    },

    delete(url) {
        return this.request(url, { method: 'DELETE' });
    },
};
