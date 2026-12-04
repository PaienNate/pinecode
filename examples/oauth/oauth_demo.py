#!/usr/bin/env python3
"""
简单的 OAuth 认证示例
演示如何使用 https://auth-api.sealdice.com/ 的 OAuth 服务完成认证

使用方法:
1. 先在 https://auth-api.sealdice.com/ 注册应用，获取 Client ID 和 Client Secret
2. 填写下面的配置信息
3. 运行脚本: python oauth_demo.py
4. 在浏览器中完成登录和授权
5. 脚本会自动获取 access_token 和用户信息
"""

import hashlib
import base64
import secrets
import json
import urllib.parse
import urllib.request
import urllib.error
import ssl
from http.server import HTTPServer, BaseHTTPRequestHandler

# ==================== 配置信息 ====================
# 请根据你注册的应用填写以下信息

CLIENT_ID = "your_client_id"          # 你的 Client ID
CLIENT_SECRET = "your_client_secret"  # 你的 Client Secret（可选，支持公开客户端）
REDIRECT_URI = "http://localhost:8080/callback"  # 回调地址，必须与注册时填写的一致

# OAuth 服务端点
AUTH_BASE_URL = "https://auth-api.sealdice.com"
AUTHORIZE_URL = f"{AUTH_BASE_URL}/oauth/authorize"
TOKEN_URL = f"{AUTH_BASE_URL}/oauth/token"
USERINFO_URL = f"{AUTH_BASE_URL}/oauth/userinfo"

# 请求的权限范围
SCOPES = "openid profile email"

# 创建 SSL 上下文（允许我们查看更详细的错误）
ssl_context = ssl.create_default_context()

# ==================== PKCE 工具函数 ====================

def generate_pkce():
    """生成 PKCE 参数，增强安全性"""
    # 生成随机 code_verifier (43-128 个字符)
    code_verifier = base64.urlsafe_b64encode(
        secrets.token_bytes(32)
    ).decode('utf-8').rstrip('=')
    
    # 计算 code_challenge (SHA256 哈希)
    code_challenge = base64.urlsafe_b64encode(
        hashlib.sha256(code_verifier.encode()).digest()
    ).decode('utf-8').rstrip('=')
    
    return code_verifier, code_challenge

def generate_state():
    """生成随机 state 参数，防止 CSRF 攻击"""
    return secrets.token_urlsafe(16)

# ==================== OAuth 流程 ====================

# 全局变量存储状态
oauth_state = {
    'code_verifier': None,
    'state': None,
    'access_token': None,
    'error': None,
}

class CallbackHandler(BaseHTTPRequestHandler):
    """处理 OAuth 回调的 HTTP 处理器"""
    
    def log_message(self, format, *args):
        # 自定义日志格式
        print(f"[HTTP] {self.address_string()} - {format % args}")
    
    def do_GET(self):
        """处理回调请求"""
        print(f"\n[回调] 收到请求: {self.path}")
        
        parsed = urllib.parse.urlparse(self.path)
        params = urllib.parse.parse_qs(parsed.query)
        
        # 检查是否有错误
        if 'error' in params:
            error = params['error'][0]
            error_desc = params.get('error_description', [''])[0]
            print(f"[回调] ❌ 授权失败!")
            print(f"[回调] 错误码: {error}")
            print(f"[回调] 错误描述: {error_desc}")
            
            self.send_response(400)
            self.send_header('Content-type', 'text/html; charset=utf-8')
            self.end_headers()
            self.wfile.write(f"""
            <html>
            <head><meta charset="UTF-8"></head>
            <body style="font-family: Arial; text-align: center; padding: 50px;">
                <h2 style="color: red;">❌ 授权失败</h2>
                <p><strong>错误:</strong> {error}</p>
                <p><strong>描述:</strong> {error_desc}</p>
                <p style="color: #666; margin-top: 30px;">请回到终端查看详情</p>
            </body>
            </html>
            """.encode('utf-8'))
            
            oauth_state['error'] = f"{error}: {error_desc}"
            return
        
        # 获取授权码
        code = params.get('code', [None])[0]
        state = params.get('state', [None])[0]
        
        print(f"[回调] 授权码 (code): {code[:30]}..." if code else "[回调] ❌ 未收到授权码!")
        print(f"[回调] 状态码 (state): {state}")
        print(f"[回调] 期望的 state: {oauth_state['state']}")
        
        if not code:
            print("[回调] ❌ 错误: 未收到授权码")
            self.send_response(400)
            self.send_header('Content-type', 'text/html; charset=utf-8')
            self.end_headers()
            self.wfile.write("<h2>错误: 未收到授权码</h2>".encode('utf-8'))
            oauth_state['error'] = "未收到授权码"
            return
        
        # 验证 state 防止 CSRF
        if state != oauth_state['state']:
            print(f"[回调] ❌ State 验证失败! 期望: {oauth_state['state']}, 实际: {state}")
            self.send_response(400)
            self.send_header('Content-type', 'text/html; charset=utf-8')
            self.end_headers()
            self.wfile.write("<h2>错误: State 验证失败，可能存在 CSRF 攻击</h2>".encode('utf-8'))
            oauth_state['error'] = "State 验证失败"
            return
        
        print("[回调] ✅ State 验证通过")
        print(f"\n===== 步骤 3: 用授权码换取 Token =====")
        
        # 用授权码换取 Token
        try:
            print(f"[Token] 请求地址: {TOKEN_URL}")
            print(f"[Token] 使用 code_verifier: {oauth_state['code_verifier'][:30]}...")
            
            token_data = exchange_code_for_token(code)
            
            print(f"[Token] ✅ 请求成功!")
            print(f"[Token] Access Token: {token_data['access_token'][:40]}...")
            print(f"[Token] Token 类型: {token_data.get('token_type', 'Bearer')}")
            print(f"[Token] 有效期: {token_data.get('expires_in', 'unknown')} 秒")
            print(f"[Token] 授权范围: {token_data.get('scope', 'unknown')}")
            
            if token_data.get('refresh_token'):
                print(f"[Token] Refresh Token: {token_data['refresh_token'][:40]}...")
            
            oauth_state['access_token'] = token_data['access_token']
            
            # 获取用户信息
            print(f"\n===== 步骤 4: 获取用户信息 =====")
            print(f"[UserInfo] 请求地址: {USERINFO_URL}")
            
            user_info = get_user_info(token_data['access_token'])
            
            print(f"[UserInfo] ✅ 请求成功!")
            print("\n===== 用户信息 =====")
            user_info_str = json.dumps(user_info, indent=2, ensure_ascii=False)
            print(user_info_str)
            
            # 返回成功页面
            self.send_response(200)
            self.send_header('Content-type', 'text/html; charset=utf-8')
            self.end_headers()
            self.wfile.write(f"""
            <html>
            <head>
                <meta charset="UTF-8">
                <style>
                    body {{ font-family: Arial, sans-serif; text-align: center; padding: 50px; background: #f5f5f5; }}
                    .container {{ background: white; padding: 40px; border-radius: 10px; max-width: 600px; margin: 0 auto; box-shadow: 0 2px 10px rgba(0,0,0,0.1); }}
                    h2 {{ color: #4CAF50; }}
                    .info {{ text-align: left; background: #f9f9f9; padding: 15px; border-radius: 5px; margin: 20px 0; }}
                    .info pre {{ margin: 0; white-space: pre-wrap; word-wrap: break-word; }}
                    .success {{ color: #4CAF50; font-size: 60px; margin: 20px 0; }}
                </style>
            </head>
            <body>
                <div class="container">
                    <div class="success">✅</div>
                    <h2>认证成功！</h2>
                    <p>授权流程已完成，请回到终端查看完整信息。</p>
                    <div class="info">
                        <strong>用户信息:</strong>
                        <pre>{user_info_str}</pre>
                    </div>
                    <p style="color: #666; font-size: 14px;">可以关闭此页面了</p>
                </div>
            </body>
            </html>
            """.encode('utf-8'))
            
            print("\n===== 认证成功! =====")
            
        except urllib.error.HTTPError as e:
            error_body = e.read().decode('utf-8')
            print(f"[错误] ❌ HTTP 错误 {e.code}: {e.reason}")
            print(f"[错误] 响应内容: {error_body}")
            oauth_state['error'] = f"HTTP {e.code}: {error_body}"
            
            self.send_response(500)
            self.send_header('Content-type', 'text/html; charset=utf-8')
            self.end_headers()
            self.wfile.write(f"<h2>错误: HTTP {e.code}</h2><pre>{error_body}</pre>".encode('utf-8'))
            
        except Exception as e:
            print(f"[错误] ❌ 异常: {type(e).__name__}: {e}")
            import traceback
            traceback.print_exc()
            oauth_state['error'] = str(e)
            
            self.send_response(500)
            self.send_header('Content-type', 'text/html; charset=utf-8')
            self.end_headers()
            self.wfile.write(f"<h2>错误: {str(e)}</h2>".encode('utf-8'))

def exchange_code_for_token(code):
    """用授权码换取 Access Token"""
    data = {
        'grant_type': 'authorization_code',
        'code': code,
        'redirect_uri': REDIRECT_URI,
        'client_id': CLIENT_ID,
        'code_verifier': oauth_state['code_verifier'],
    }
    
    # 如果提供了 Client Secret，则添加（机密客户端需要）
    if CLIENT_SECRET and CLIENT_SECRET != "your_client_secret":
        data['client_secret'] = CLIENT_SECRET
        print(f"[Token] 使用 Client Secret 进行认证")
    else:
        print(f"[Token] 使用 PKCE 公开客户端模式（无 Client Secret）")
    
    post_data = json.dumps(data).encode('utf-8')
    print(f"[Token] 请求体: {json.dumps({k: v[:20]+'...' if isinstance(v, str) and len(v) > 20 else v for k, v in data.items()})}")
    
    req = urllib.request.Request(
        TOKEN_URL,
        data=post_data,
        headers={
            'Content-Type': 'application/json',
            'User-Agent': 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36'
        },
        method='POST'
    )
    
    try:
        with urllib.request.urlopen(req, context=ssl_context, timeout=30) as response:
            result = json.loads(response.read().decode('utf-8'))
            return result
    except urllib.error.HTTPError as e:
        print(f"[Token] ❌ 请求失败: {e.code} {e.reason}")
        error_body = e.read().decode('utf-8')
        print(f"[Token] 错误响应: {error_body}")
        raise

def get_user_info(access_token):
    """使用 Access Token 获取用户信息"""
    req = urllib.request.Request(
        USERINFO_URL,
        headers={
            'Authorization': f'Bearer {access_token}',
            'User-Agent': 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36'
        }
    )
    
    with urllib.request.urlopen(req, context=ssl_context, timeout=30) as response:
        return json.loads(response.read().decode('utf-8'))

def main():
    print("=" * 60)
    print(" OAuth 认证示例")
    print(" 服务端: https://auth-api.sealdice.com/")
    print("=" * 60)
    
    # 检查配置
    if CLIENT_ID == "your_client_id":
        print("\n⚠️  请先修改脚本中的配置信息！")
        print("   CLIENT_ID, CLIENT_SECRET, REDIRECT_URI")
        return
    
    print(f"\n[配置]")
    print(f"  Client ID: {CLIENT_ID[:20]}...")
    print(f"  Client Secret: {'已设置' if CLIENT_SECRET and CLIENT_SECRET != 'your_client_secret' else '未设置'}")
    print(f"  Redirect URI: {REDIRECT_URI}")
    print(f"  请求权限: {SCOPES}")
    
    # 生成 PKCE 参数
    print(f"\n===== 步骤 1: 生成 PKCE 参数 =====")
    code_verifier, code_challenge = generate_pkce()
    oauth_state['code_verifier'] = code_verifier
    oauth_state['state'] = generate_state()
    
    print(f"[PKCE] code_verifier: {code_verifier[:40]}...")
    print(f"[PKCE] code_challenge: {code_challenge[:40]}...")
    print(f"[PKCE] state: {oauth_state['state']}")
    
    # 构建授权 URL
    auth_params = {
        'response_type': 'code',
        'client_id': CLIENT_ID,
        'redirect_uri': REDIRECT_URI,
        'scope': SCOPES,
        'state': oauth_state['state'],
        'code_challenge': code_challenge,
        'code_challenge_method': 'S256',
    }
    auth_url = f"{AUTHORIZE_URL}?{urllib.parse.urlencode(auth_params)}"
    
    print(f"\n===== 步骤 2: 浏览器授权 =====")
    print(f"请在浏览器中访问以下 URL 完成授权:\n")
    print("-" * 60)
    print(auth_url)
    print("-" * 60)
    print(f"\n等待回调到 {REDIRECT_URI} ...")
    print("提示: 如果浏览器无法访问 localhost:8080，请复制回调 URL 中的 code 参数")
    
    # 启动 HTTP 服务器等待回调
    try:
        server = HTTPServer(('localhost', 8080), CallbackHandler)
        print(f"\n[HTTP] 服务器已启动，监听 localhost:8080")
        server.handle_request()  # 只处理一个请求
        
        if oauth_state.get('error'):
            print(f"\n❌ 认证失败: {oauth_state['error']}")
        elif oauth_state.get('access_token'):
            print(f"\n✅ Access Token 获取成功!")
            print(f"   Token: {oauth_state['access_token'][:50]}...")
        else:
            print(f"\n⚠️  未获取到 Token，也没有错误信息")
            
    except OSError as e:
        print(f"\n❌ 无法启动 HTTP 服务器: {e}")
        print("端口 8080 可能已被占用")
        print("\n请使用手动模式:")
        print("1. 在浏览器中打开上面的授权 URL")
        print("2. 授权后，复制回调 URL 中的 code 参数")
        print("3. 运行: python oauth_manual.py <code> <code_verifier>")
        print(f"\ncode_verifier: {oauth_state['code_verifier']}")
    
    print("\n" + "=" * 60)
    print(" 认证流程结束")
    print("=" * 60)

if __name__ == "__main__":
    main()
