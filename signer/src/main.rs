//! 무브박스가 부르는 도우미. 무료 Apple 계정으로 넣은 아이폰 앱의 사용 허가를 Apple 에서 새로 받고, 필요하면 앱을 다시 서명해 넣는다.
//!
//! 한 번 부르면 한 가지 일만 하고 끝난다. 표준 입력으로 시킬 일을 JSON 한 줄로 받고, 표준 출력으로 JSON 을 한 줄씩 답한다.
//! 암호는 로그인하는 동안에만 쓰고 어디에도 적지 않는다. 로그인 뒤에 받은 표(토큰)만 Windows 의 자격 증명에 둔다.

mod fail;
mod servers;
mod vault;
mod work;

use serde::{Deserialize, de::DeserializeOwned};
use serde_json::{Value, json};
use std::{io::Write, path::PathBuf, process::exit};
use tokio::{
    io::{AsyncBufReadExt, BufReader, Lines, Stdin, stdin},
    sync::Mutex,
};

/// 시킬 수 있는 일들
#[derive(Deserialize)]
#[serde(tag = "do", rename_all = "lowercase")]
enum Ask {
    /// 로그인해 둔 계정이 있는지
    Status,
    /// 로그인. 확인 번호가 필요하면 물어본다. team 은 지금 아이폰에 든 앱을 넣은 계정의 번호
    Login { email: String, password: String, #[serde(default)] team: String },
    /// 이 앱의 허가를 새로 받는다
    Renew { app: String, name: String, udid: String, device: String },
    /// 앱을 다시 서명해 케이블로 넣는다. replace 면 서명 인증서 자리가 없을 때 옛것을 버리고 새로 만든다
    Install { ipa: PathBuf, udid: String, device: String, #[serde(default)] team: String, #[serde(default)] replace: bool },
    /// 이미 서명한 앱을 그대로 넣는다(시험용)
    Put { app: PathBuf, udid: String },
    /// 확인값 서버들이 살아 있는지 본다(시험용)
    Servers,
    /// 비밀을 두는 곳이 제대로 되는지 본다(시험용)
    Vault,
    /// 로그인을 지운다
    Logout,
}

/// 무브박스와 나누는 말
pub struct Talk(Mutex<Lines<BufReader<Stdin>>>);

impl Talk {
    pub fn say(&self, v: Value) {
        let mut out = std::io::stdout().lock();
        let _ = writeln!(out, "{v}");
        let _ = out.flush();
    }

    pub async fn hear<T: DeserializeOwned>(&self) -> Option<T> {
        let line = self.0.lock().await.next_line().await.ok()??;
        serde_json::from_str(&line).ok()
    }
}

#[tokio::main]
async fn main() {
    #[allow(deprecated)] // 라이브러리들이 아직 이것을 쓴다
    let _ = rustls::crypto::ring::default_provider().install_default();
    let _ = isideload::init();
    tracing_subscriber::fmt().with_writer(std::io::stderr).with_ansi(false).with_target(false).without_time().with_max_level(tracing::Level::INFO).init();
    let talk = std::sync::Arc::new(Talk(Mutex::new(BufReader::new(stdin()).lines())));
    let Some(ask) = talk.hear::<Ask>().await else {
        talk.say(json!({"error": {"kind": "ask", "code": 0, "text": "시킨 일을 알아듣지 못함"}}));
        exit(2);
    };
    let done = match ask {
        Ask::Status => work::status(),
        Ask::Login { email, password, team } => work::login(&email, &password, &team, talk.clone()).await,
        Ask::Renew { app, name, udid, device } => work::renew(&app, &name, &udid, &device).await,
        Ask::Install { ipa, udid, device, team, replace } => work::install(ipa, &udid, &device, &team, replace, talk.clone()).await,
        Ask::Put { app, udid } => work::put(&app, &udid, talk.clone(), 0.0).await.map(|_| json!({})),
        Ask::Servers => Ok(servers::look().await),
        Ask::Vault => vault::trial().map(|_| json!({})),
        Ask::Logout => work::logout(),
    };
    match done {
        Ok(v) => talk.say(json!({"done": v})),
        Err(f) => {
            talk.say(json!({"error": f}));
            exit(1);
        }
    }
}
