# 用途 发布失败时恢复原有业务进程和前端配置，并清理本次临时文件。
# 参数 无，通过退出状态判断是否需要恢复。
# 返回值 保留发布退出状态。恢复异常时保留备份目录供定位。
finish_release() {
  local status=$?
  trap - EXIT
  if (( status != 0 && switched == 1 )); then
    local restored=0
    systemctl stop "$service" || restored=1
    if [[ -e "$transaction/previous-binary" || -L "$transaction/previous-binary" ]]; then
      cp -a -- "$transaction/previous-binary" "$transaction/restore-binary" &&
        mv -Tf -- "$transaction/restore-binary" "$binary" || restored=1
    else
      rm -f -- "$binary" || restored=1
    fi
    if [[ -f "$transaction/previous-override" ]]; then
      cp -a -- "$transaction/previous-override" "$override" || restored=1
    else
      rm -f -- "$override" || restored=1
    fi
    if (( assistant_enabled )); then
      if [[ -f "$transaction/previous-assistant.env" ]]; then
        cp -a -- "$transaction/previous-assistant.env" "$assistant_env" || restored=1
      else
        rm -f -- "$assistant_env" || restored=1
      fi
    fi
    systemctl daemon-reload || restored=1
    if (( restored == 0 && previously_active == 1 )); then
      systemctl start "$service" || restored=1
    fi
    if (( restored != 0 )); then
      printf '回退失败，备份保留在 %s\n' "$transaction" >&2
      return "$status"
    fi
  fi
  if (( status != 0 )) && [[ -n "$web" ]]; then
    rm -rf -- "$web"
  fi
  rm -rf -- "$transaction"
  return "$status"
}

trap finish_release EXIT
